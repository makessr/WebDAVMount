package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"webdavmount/internal/connectionbackup"
	"webdavmount/internal/providers"
)

func TestMEGACodeSessionTransaction(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	var remote string
	removedCode := false
	restoredSession := false
	fixture := "synthetic-session-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input map[string]any
		_ = json.NewDecoder(r.Body).Decode(&input)
		switch r.URL.Path {
		case "/config/create":
			remote, _ = input["name"].(string)
			parameters, _ := input["parameters"].(map[string]any)
			if parameters["session_id"] == fixture && parameters["2fa"] == nil {
				restoredSession = true
			} else if parameters["2fa"] != "024680" || parameters["session_id"] != nil {
				t.Error("wrong one-time configuration")
			}
		case "/operations/stat":
			if input["fs"] != remote+":" {
				t.Error("verification ran for a different profile")
			}
		case "/config/get":
			_ = json.NewEncoder(w).Encode(map[string]string{"session_id": fixture, "master_key": "AAECAwQFBgcICQoLDA0ODw=="})
			return
		case "/config/unset":
			keys, _ := input["keys"].([]any)
			removedCode = input["name"] == remote && len(keys) == 1 && keys[0] == "2fa"
		default:
			t.Error("unexpected API", r.URL.Path)
		}
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	s.addr, s.client = server.URL, server.Client()
	profile, err := s.SaveMEGAConnection(Profile{Provider: providers.MEGA, User: "fixture@example.test", Name: "Fixture", Drive: "W:", Password: "fixture-password"}, "024680")
	if err != nil || !removedCode || profile.Password != "" || profile.MEGASession != nil {
		t.Fatal("verified one-time login was not committed safely", err)
	}
	encrypted, err := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypt(encrypted, true)
	if err != nil || bytes.Contains(plain, []byte("024680")) || !bytes.Contains(plain, []byte(fixture)) {
		t.Fatal("once-only code or saved session persistence is incorrect")
	}
	var reopened []Profile
	if json.Unmarshal(plain, &reopened) != nil || len(reopened) != 1 {
		t.Fatal("cannot reopen the saved profile")
	}
	if err := s.configure(reopened[0]); err != nil || !restoredSession {
		t.Fatal("reopened engine did not restore MEGA session", err)
	}
}

func TestMEGAEngineSendsOnceOnlyCode(t *testing.T) {
	received := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request []map[string]string
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request) != 1 {
			t.Error("invalid fixture request", err)
			w.WriteHeader(500)
			return
		}
		switch request[0]["a"] {
		case "us0":
			_, _ = io.WriteString(w, `[{"v":1}]`)
		case "us":
			select {
			case received <- request[0]["mfa"]:
			default:
			}
			_, _ = io.WriteString(w, `[-26]`)
		default:
			t.Error("unexpected MEGA fixture action")
		}
	}))
	defer server.Close()
	t.Setenv("X_MEGA_API_URL", server.URL)
	s := migrationTestDesktop(t)
	_, err := s.SaveMEGAConnection(Profile{Provider: providers.MEGA, User: "fixture@example.test", Name: "Fixture", Drive: "W:", Password: "fixture-password"}, "024680")
	if err == nil || !strings.Contains(err.Error(), "双重验证") || strings.Contains(err.Error(), "024680") || len(s.profiles) != 0 {
		t.Fatal("MEGA login refusal committed state or exposed a code", err)
	}
	select {
	case code := <-received:
		if code != "024680" {
			t.Fatal("wrong code forwarded")
		}
	default:
		t.Fatal("rclone did not submit the one-time code")
	}
}

func TestEnginePerConnectionProxyRoutes(t *testing.T) {
	var hits [2]chan string
	var proxies [2]*httptest.Server
	for i := range proxies {
		hits[i] = make(chan string, 1)
		proxies[i] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case hits[i] <- r.Host:
			default:
			}
			w.WriteHeader(407)
		}))
		defer proxies[i].Close()
	}
	s := migrationTestDesktop(t)
	if !s.connectionProxyAvailable {
		t.Fatal("project engine must support per-connection overrides")
	}
	for i, proxy := range proxies {
		host, port, _ := net.SplitHostPort(proxy.Listener.Addr().String())
		number, _ := strconv.Atoi(port)
		p := Profile{ID: "fixture" + randomID(), URL: "https://proxy-only-" + strconv.Itoa(i) + ".example.test/dav/",
			Proxy: &ProxySettings{Mode: "manual", Host: host, Port: number, Protocol: "http"}}
		if err := s.configure(p); err != nil {
			t.Fatal(err)
		}
		_, _ = s.call("operations/list", map[string]string{"fs": p.remoteFS(), "remote": ""})
		select {
		case target := <-hits[i]:
			if target != "proxy-only-"+strconv.Itoa(i)+".example.test:443" {
				t.Fatal("request followed the wrong route")
			}
		default:
			t.Fatal("connection bypassed its assigned proxy")
		}
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<multistatus xmlns="DAV:"></multistatus>`)
	}))
	defer origin.Close()
	direct := Profile{ID: "fixture" + randomID(), URL: origin.URL, Proxy: &ProxySettings{Mode: "direct"}}
	if err := s.configure(direct); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.call("config/get", map[string]string{"name": direct.ID})
	if err != nil || cfg["override.http_proxy"] != "direct" {
		t.Fatal("direct route override missing", err)
	}
}

func TestObjectCredentialMapping(t *testing.T) {
	for _, test := range []struct {
		kind, address, user, secret, field, expected string
		options                                      providers.ObjectOptions
	}{
		{providers.AWS, "https://s3.us-east-1.amazonaws.com/example-bucket", "fixture-key", "fixture-secret", "session_token", "fixture-token", providers.ObjectOptions{Mode: "session", SessionToken: "fixture-token"}},
		{providers.AWS, "https://objects.example.test/example-bucket", "fixture-key", "fixture-secret", "endpoint", "https://objects.example.test", providers.ObjectOptions{Region: "eu-west-3"}},
		{providers.Azure, "https://fixture.blob.core.windows.net/container", "fixture", "?sr=c&sig=fixture", "sas_url", "https://fixture.blob.core.windows.net/container?sr=c&sig=fixture", providers.ObjectOptions{Mode: "sas"}},
		{providers.Azure, "https://fixture.blob.core.windows.net/container", "fixture", "fixture-secret", "client_secret", "fixture-secret", providers.ObjectOptions{Mode: "entra", Tenant: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", ClientID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"}},
	} {
		_, params, err := providers.ObjectEngineConfig(test.kind, test.address, test.user, test.secret, "", &test.options)
		if err != nil || params[test.field] != test.expected || params["env_auth"] != "false" {
			t.Fatal("incorrect explicit object-store credential mapping", test.kind, test.field, err)
		}
	}
	if _, _, err := providers.ObjectEngineConfig(providers.Azure, "https://fixture.blob.core.windows.net/container", "fixture",
		"https://elsewhere.blob.core.windows.net/container?sr=c&sig=fixture", "", &providers.ObjectOptions{Mode: "sas"}); err == nil {
		t.Fatal("SAS accepted for unrelated account")
	}
}

func TestObjectCredentialBackupCompatibility(t *testing.T) {
	p := Profile{Provider: providers.AWS, User: "fixture-key", Password: "fixture-secret",
		URL: "https://objects.example.test/example-bucket", Name: "Example", Drive: "V:",
		Storage: &providers.ObjectOptions{Mode: "session", Region: "eu-west-3", SessionToken: "fixture-token"}}
	if p.public().Storage.SessionToken != "" || p.Storage.SessionToken == "" {
		t.Fatal("redaction lost or exposed original session token")
	}
	entry := connectionbackup.Connection{Provider: p.Provider, User: p.User, Password: p.Password, URL: p.URL, Name: p.Name, Drive: p.Drive, Storage: p.Storage}
	backup := connectionbackup.Archive{Version: 4, IncludesPasswords: true, Connections: []connectionbackup.Connection{entry}}
	password := "fixture-backup-password"
	data, err := connectionbackup.Seal(backup, password)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := connectionbackup.Open(data, password)
	if err != nil || *opened.Connections[0].Storage != *p.Storage {
		t.Fatal("portable credential options did not survive encryption and restore", err)
	}
	backup.IncludesPasswords = false
	backup.Connections[0].Password = ""
	if _, err = connectionbackup.Seal(backup, password); err == nil {
		t.Fatal("passwordless backup accepted a session token")
	}
}

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"webdavmount/internal/providers"
)

func TestCloudLoopbackAuthorizationCancellation(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_CLOUD_LOOPBACK") != "1" {
		t.Skip("requires the isolated OAuth callback port")
	}
	s := migrationTestDesktop(t)
	id := "lifecycle" + randomID()
	raw, err := s.call("config/create", map[string]any{"name": id, "type": "drive", "parameters": map[string]string{
		"scope": "drive.readonly", "client_id": "fixture.apps.googleusercontent.com", "client_secret": "fixture", "config_auth_no_browser": "true"},
		"opt": map[string]bool{"nonInteractive": true}})
	if err != nil {
		t.Fatal(err)
	}
	state, _ := raw["State"].(string)
	if strings.TrimSpace(state) == "" {
		t.Fatal("missing browser challenge")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := s.continueCloudLogin(ctx, &cloudLoginSession{remote: id, state: state}, "true")
		result <- err
	}()
	waitStatus := func(expected string) bool {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			raw, err := s.call("config/oauthstatus", nil)
			if err == nil && raw["status"] == expected {
				return true
			}
			time.Sleep(20 * time.Millisecond)
		}
		return false
	}
	if !waitStatus("running") {
		t.Fatal("loopback authorization server did not start")
	}
	cancel()
	if err := <-result; err == nil {
		t.Fatal("cancelled request succeeded")
	}
	if !waitStatus("stopped") {
		t.Fatal("callback listener survived cancellation")
	}
}

const fixtureCloudToken = `{"access_token":"synthetic-access","refresh_token":"synthetic-refresh","expiry":"2030-01-01T00:00:00Z"}`

func TestCloudEditPreservesRenewedEngineGrant(t *testing.T) {
	service := favoriteTestService(t)
	service.done = make(chan struct{})
	grant := providers.CloudGrant{
		Token: fixtureCloudToken, ClientID: "fixture.apps.googleusercontent.com", ClientSecret: "fixture",
	}
	old := Profile{ID: "dav-fixture", Provider: providers.Workspace, User: "shared-drive",
		Name: "Original", Drive: "V:", Password: grant.Encode()}
	service.profiles = append(service.profiles, old)
	renewed := strings.Replace(fixtureCloudToken, "synthetic-refresh", "renewed-refresh", 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/mount/listmounts":
			_, _ = w.Write([]byte(`{"mountPoints":[]}`))
		case "/config/get":
			var body map[string]string
			if json.NewDecoder(request.Body).Decode(&body) != nil || body["name"] != old.ID {
				t.Error("read the wrong engine configuration")
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": renewed})
		default:
			t.Error("metadata edit modified engine configuration", request.URL.Path)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	service.addr, service.client = server.URL, server.Client()

	edit := Profile{ID: old.ID, Provider: old.Provider, Name: "Edited", Drive: "W:"}
	saved, err := service.Save(edit)
	if err != nil || saved.ID != old.ID || saved.Password != "" || saved.User != old.User || saved.Drive != "W:" {
		t.Fatal("metadata edit failed to keep connection identity and resource", err)
	}
	protected, err := os.ReadFile(filepath.Join(service.dir, "profiles.enc"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypt(protected, true)
	var profiles []Profile
	if err != nil || json.Unmarshal(plain, &profiles) != nil || len(profiles) != 3 {
		t.Fatal("cannot reopen encrypted connection data", err)
	}
	grant.Token = renewed
	stored := profiles[2]
	if stored.Name != "Edited" || stored.Password != grant.Encode() {
		t.Fatal("metadata or renewed credential was not saved")
	}
}

func TestCloudEditAndRestartWithEngine(t *testing.T) {
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(engine); os.IsNotExist(err) {
		t.Skip("needs rclone")
	}
	dir := t.TempDir()
	service, err := newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if service != nil {
			service.close()
		}
	}()
	grant := providers.CloudGrant{Token: fixtureCloudToken}
	profile := Profile{Provider: providers.OneDrive, User: "personal:test-drive", Name: "测试云盘",
		Drive: "V:", Password: grant.Encode()}
	saved, err := service.saveProfileLocked(profile)
	if err != nil {
		t.Fatal(err)
	}

	// Inject the same configuration change made by an OAuth token refresh.
	// The engine never contacts a cloud service in this test.
	grant.Token = strings.Replace(fixtureCloudToken, "synthetic-refresh", "rotated-refresh", 1)
	_, err = service.call("config/update", map[string]any{
		"name": saved.ID, "parameters": map[string]string{"token": grant.Token},
		"opt": map[string]bool{"nonInteractive": true},
	})
	if err != nil {
		t.Fatal("could not simulate token rotation", err)
	}
	id := saved.ID
	saved.Name, saved.Drive = "更新后的名称", "W:"
	saved, err = service.Save(saved)
	if err != nil || saved.ID != id || saved.Password != "" {
		t.Fatal("could not save metadata with the same engine identity", err)
	}
	service.close()
	service, err = newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.find(id)
	if err != nil || restored.Name != saved.Name || restored.Drive != saved.Drive || restored.User != profile.User {
		t.Fatal("connection metadata did not survive restart", err)
	}
	config, err := service.call("config/get", map[string]string{"name": id})
	if err != nil || config["token"] != grant.Token || config["drive_id"] != "test-drive" {
		t.Fatal("rotated credential or resource not restored to the engine", err)
	}
}

func TestCloudLoginBoundChoiceAndEncryptedGrant(t *testing.T) {
	service := favoriteTestService(t)
	service.done = make(chan struct{})
	var savedToken string
	renewed := strings.Replace(fixtureCloudToken, "synthetic-refresh", "renewed-refresh", 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		response := map[string]any{}
		switch request.URL.Path {
		case "/config/create":
			params, _ := body["parameters"].(map[string]any)
			if strings.HasPrefix(body["name"].(string), "login") {
				if params["access_scopes"] != "Files.Read Files.Read.All offline_access" {
					t.Error("unexpected Microsoft scopes")
				}
				response = map[string]any{"State": "browser-state", "Option": map[string]any{"Name": "config_is_local"}}
			} else {
				savedToken, _ = params["token"].(string)
			}
		case "/config/update":
			opts := body["opt"].(map[string]any)
			switch opts["state"] {
			case "browser-state":
				if opts["result"] != "true" {
					t.Error("browser mode not selected")
				}
				response = map[string]any{"State": "pick-state", "Option": map[string]any{"Name": "config_driveid", "Examples": []map[string]string{{"Value": "b!valid-id", "Help": "Business files"}}}}
			case "pick-state":
				if opts["result"] != "b!valid-id" {
					t.Error("unapproved choice forwarded")
				}
			default:
				t.Error("unexpected authorization state")
			}
		case "/config/get":
			token := fixtureCloudToken
			if strings.HasPrefix(body["name"].(string), "dav") {
				token = renewed
			}
			response = map[string]any{"token": token, "drive_type": "business", "drive_id": "b!valid-id"}
		case "/config/delete":
		default:
			t.Error("unexpected request", request.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	service.addr, service.client = server.URL, server.Client()
	step, err := service.AuthorizeCloud(providers.Microsoft365, "", "", "", "", "")
	if err != nil || step.Ready || len(step.Choices) != 1 {
		t.Fatal("drive selection not returned", err)
	}
	if _, err := service.AuthorizeCloud(providers.Microsoft365, step.Ticket, "unlisted", "", "", ""); err == nil {
		t.Fatal("unlisted drive accepted")
	}
	step, err = service.AuthorizeCloud(providers.Microsoft365, step.Ticket, "b!valid-id", "", "", "")
	if err != nil || !step.Ready {
		t.Fatal("authorization did not finish", err)
	}
	p := Profile{Provider: providers.Microsoft365, Name: "Fixture profile", Drive: "V:"}
	result, err := service.SaveCloudConnection(p, step.Ticket)
	if err != nil || result.Password != "" || savedToken != fixtureCloudToken {
		t.Fatal("authorization not saved or credential returned", err)
	}
	if _, err := service.SaveCloudConnection(p, step.Ticket); err == nil {
		t.Fatal("already consumed ticket accepted")
	}
	protected, err := os.ReadFile(filepath.Join(service.dir, "profiles.enc"))
	if err != nil || bytes.Contains(protected, []byte("synthetic-refresh")) {
		t.Fatal("credential not encrypted", err)
	}
	grant, valid := providers.DecodeGrant(service.profiles[len(service.profiles)-1].Password)
	if !valid || grant.Token != fixtureCloudToken {
		t.Fatal("stored grant cannot be reopened")
	}
	service.persistRenewedCloudTokens()
	protected, err = os.ReadFile(filepath.Join(service.dir, "profiles.enc"))
	if err != nil || bytes.Contains(protected, []byte("renewed-refresh")) {
		t.Fatal("renewed credential not encrypted", err)
	}
	plain, err := crypt(protected, true)
	var profiles []Profile
	if err != nil || json.Unmarshal(plain, &profiles) != nil {
		t.Fatal("cannot reopen renewed configuration", err)
	}
	grant, valid = providers.DecodeGrant(profiles[len(profiles)-1].Password)
	if !valid || grant.Token != renewed {
		t.Fatal("renewed grant was not durably saved")
	}
}

func TestCloudRestartAndStorageBackendMapping(t *testing.T) {
	service := migrationTestDesktop(t)
	for _, test := range []struct{ kind, address, user, password, backend, wantRoot string }{
		{providers.AWS, "https://s3.us-east-1.amazonaws.com/test-bucket", "fixture", "fixture", "s3", "test-bucket"},
		{providers.Alibaba, "https://oss-cn-hangzhou.aliyuncs.com/test-bucket", "fixture", "fixture", "s3", "test-bucket"},
		{providers.Azure, "https://fixtureacct.blob.core.windows.net/test-container", "fixtureacct", "fixture", "azureblob", "test-container"},
		{providers.B2, "https://api.backblazeb2.com/Test-Bucket", "fixture", "fixture", "b2", "Test-Bucket"},
		{providers.GoogleDrive, "", "", (providers.CloudGrant{Token: fixtureCloudToken, ClientID: "fixture.apps.googleusercontent.com", ClientSecret: "fixture"}).Encode(), "drive", ""},
		{providers.Workspace, "", "shared-drive", (providers.CloudGrant{Token: fixtureCloudToken, ClientID: "fixture.apps.googleusercontent.com", ClientSecret: "fixture"}).Encode(), "drive", ""},
		{providers.Yandex, "", "", (providers.CloudGrant{Token: fixtureCloudToken}).Encode(), "yandex", ""},
		{providers.OneDrive, "", "personal:valid-id", (providers.CloudGrant{Token: fixtureCloudToken}).Encode(), "onedrive", ""},
		{providers.SharePoint, "", "documentLibrary:b!valid-id", (providers.CloudGrant{Token: fixtureCloudToken}).Encode(), "onedrive", ""},
	} {
		t.Run(test.kind, func(t *testing.T) {
			p := Profile{ID: "fixture" + randomID(), Provider: test.kind, URL: test.address, User: test.user, Password: test.password}
			if err := service.configure(p); err != nil {
				t.Fatal("engine configuration failed", err)
			}
			config, err := service.call("config/get", map[string]any{"name": p.ID})
			if err != nil || config["type"] != test.backend || p.remoteFS() != p.ID+":"+test.wantRoot {
				t.Fatal("unexpected engine configuration or mount root", err)
			}
			if providers.IsOAuth(test.kind) && config["token"] != fixtureCloudToken {
				t.Fatal("restored token missing")
			}
		})
	}
	for _, kind := range []string{providers.GoogleDrive, providers.Workspace, providers.OneDrive, providers.Microsoft365, providers.SharePoint, providers.Yandex} {
		t.Run(kind+"-browser-challenge", func(t *testing.T) {
			backend, params, err := providers.OAuthConfig(kind, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			if providers.IsGoogle(kind) {
				params["client_id"], params["client_secret"] = "fixture.apps.googleusercontent.com", "fixture"
			}
			result, err := service.call("config/create", map[string]any{"name": "challenge" + randomID(), "type": backend, "parameters": params,
				"opt": map[string]bool{"nonInteractive": true}})
			option, _ := result["Option"].(map[string]any)
			if err != nil || result["State"] == "" || option["Name"] != "config_is_local" {
				t.Fatal("real engine did not return expected browser challenge", err)
			}
		})
	}
}

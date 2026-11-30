package desktop

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"webdavmount/internal/providers"
)

func TestYandexTokenRefreshSurvivesShutdown(t *testing.T) {
	const (
		issuer         = "oauth.yandex.com"
		disk           = "cloud-api.yandex.com"
		initialRefresh = "fixture-expired-refresh"
		newRefresh     = "fixture-rotated-refresh"
		newAccess      = "fixture-rotated-access"
		folder         = "测试目录"
	)
	var refreshes, directoryReads, tunnels atomic.Int32
	hosts := []string{issuer, disk}
	server, ca := localTLSFixture(t, hosts, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Host == issuer && r.URL.Path == "/token" && r.Method == http.MethodPost:
			if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "refresh_token" ||
				r.PostForm.Get("refresh_token") != initialRefresh {
				t.Error("unexpected refresh request")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
				return
			}
			refreshes.Add(1)
			_, _ = io.WriteString(w, `{"access_token":"`+newAccess+`","refresh_token":"`+newRefresh+`","token_type":"OAuth","expires_in":3600}`)
		case r.Host == disk && r.URL.Path == "/v1/disk/resources" && r.Method == http.MethodGet:
			if r.Header.Get("Authorization") != "OAuth "+newAccess || r.URL.Query().Get("path") != "disk:/" {
				t.Error("directory request had the wrong grant or disk path")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			directoryReads.Add(1)
			_, _ = io.WriteString(w, `{"type":"dir","_embedded":{"items":[{"type":"dir","name":"`+folder+`","modified":"2026-11-18T00:00:00Z"}]}}`)
		default:
			t.Error("unexpected request to the local OAuth fixture")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	proxy := localTLSFixtureTunnel(t, hosts, server.Listener.Addr().String(), &tunnels)
	// Keep a missing per-connection proxy override on loopback too.
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("OAuth request ignored the connection's local proxy")
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(fallback.Close)
	t.Setenv("HTTPS_PROXY", fallback.URL)
	t.Setenv("NO_PROXY", "")
	host, portText, err := net.SplitHostPort(proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(engine); os.IsNotExist(err) {
		t.Skip("needs the bundled engine")
	}
	dir := t.TempDir()
	service, err := newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if service != nil {
			service.shutdown()
		}
	}()
	expired := providers.CloudGrant{Token: `{"access_token":"fixture-expired-access","refresh_token":"` + initialRefresh + `","expiry":"2000-01-01T00:00:00Z","token_type":"OAuth"}`}
	p, err := service.saveProfileLocked(Profile{Provider: providers.Yandex, Name: "续期测试", Drive: "W:", Password: expired.Encode(),
		Proxy: &ProxySettings{Mode: "manual", Protocol: "http", Host: host, Port: port}})
	if err != nil || p.Password != "" {
		t.Fatal("failed to save isolated authorization", err)
	}
	browse := func() {
		t.Helper()
		// Trust only the local fixture on this private engine remote.
		if _, err := service.call("config/update", map[string]any{"name": p.ID,
			"parameters": map[string]string{"override.ca_cert": ca}, "opt": map[string]bool{"nonInteractive": true}}); err != nil {
			t.Fatal("could not set isolated CA", err)
		}
		result, err := service.Browse(p.ID, "")
		if err != nil {
			t.Fatal("could not read the fixture directory", err)
		}
		items, ok := result["list"].([]any)
		if !ok || len(items) != 1 || items[0].(map[string]any)["Name"] != folder {
			t.Fatal("unexpected directory listing")
		}
	}
	browse()
	if refreshes.Load() != 1 || directoryReads.Load() == 0 {
		t.Fatal("the engine did not refresh before reading")
	}
	service.shutdown()
	service = nil
	encrypted, err := os.ReadFile(filepath.Join(dir, "profiles.enc"))
	if err != nil || bytes.Contains(encrypted, []byte(newRefresh)) || bytes.Contains(encrypted, []byte(newAccess)) {
		t.Fatal("connection file is missing or contains a cleartext token", err)
	}
	service, err = newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.find(p.ID)
	grant, valid := providers.DecodeGrant(restored.Password)
	if err != nil || !valid || !bytes.Contains([]byte(grant.Token), []byte(newRefresh)) || !bytes.Contains([]byte(grant.Token), []byte(newAccess)) {
		t.Fatal("the renewed grant did not survive shutdown", err)
	}
	before := directoryReads.Load()
	browse()
	if refreshes.Load() != 1 || directoryReads.Load() <= before || tunnels.Load() < 3 {
		t.Fatal("reopened engine did not separately read the directory with the renewed grant")
	}
}

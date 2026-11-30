package desktop

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestReadOnlyWebDAVWinFspRecoversAfterConnectionDrop(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_NETWORK_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated WinFsp network acceptance")
	}
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two unused drive letters required", err)
	}
	s := migrationTestDesktop(t)
	root := t.TempDir()
	const file = "recovery.txt"
	const content = "synthetic network recovery payload"
	if err := os.WriteFile(filepath.Join(root, file), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(startConnectionAcceptanceDAV(t, s.cmd.Path, root))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	var offline atomic.Bool
	var dropped atomic.Int32
	interrupted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error("could not close the fixture connection", err)
				return
			}
			dropped.Add(1)
			_ = conn.Close()
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(interrupted.Close)
	healthy := httptest.NewServer(proxy)
	t.Cleanup(healthy.Close)
	first, err := s.Save(Profile{Name: "Interrupted fixture", URL: interrupted.URL, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Save(Profile{Name: "Healthy fixture", URL: healthy.URL, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range []Profile{first, second} {
		if err := s.Mount(profile.ID); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := s.Unmount(profile.ID); err != nil {
				t.Error("could not unmount fixture drive", err)
			}
		})
	}
	pid := s.cmd.Process.Pid
	interruptedFile := filepath.Join(first.Drive+"\\", file)
	healthyFile := filepath.Join(second.Drive+"\\", file)
	offline.Store(true)
	if _, err := os.ReadFile(interruptedFile); err == nil || dropped.Load() == 0 {
		t.Fatal("uncached read did not encounter a dropped connection", err)
	}
	if data, err := os.ReadFile(healthyFile); err != nil || string(data) != content {
		t.Fatal("unrelated drive was interrupted", err)
	}
	t.Log("uncached read surfaced the transport failure, while the other drive remained readable")
	offline.Store(false)
	waitWritableCondition(t, "read through the original drive after restoring the endpoint", func() bool {
		data, err := os.ReadFile(interruptedFile)
		return err == nil && string(data) == content
	})
	state, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	mounts, ok := state["mounts"].([]map[string]any)
	if !ok || len(mounts) != 2 || state["engineOnline"] != true || s.cmd.Process.Pid != pid {
		t.Fatalf("mount ownership or engine changed during recovery: %+v", mounts)
	}
	for _, profile := range []Profile{first, second} {
		found := false
		for _, mount := range mounts {
			if mount["ProfileID"] == profile.ID && mount["MountPoint"] == profile.Drive && mount["Writable"] != true {
				found = true
			}
		}
		if !found {
			t.Fatalf("connection lost its original read-only drive: %s", profile.Drive)
		}
	}
	t.Log("restored endpoint was readable through the same read-only drive and engine without remounting")
}

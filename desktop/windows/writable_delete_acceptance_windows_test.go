package desktop

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProtectedDeleteWinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_DELETE_ENGINE")
	if engine == "" {
		t.Skip("requires the isolated delete engine")
	}
	root := t.TempDir()
	for _, name := range []string{"删除 #%.txt", "changed.txt", "uncertain.txt", "editing.txt", "pending.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("original "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(startConnectionAcceptanceDAV(t, engine, root, "--dir-cache-time", "0s"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	var mu sync.Mutex
	attempts := make(map[string]int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		name := strings.TrimPrefix(r.URL.Path, "/")
		if r.Method == http.MethodPut && name == "pending.txt" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method != http.MethodDelete {
			proxy.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(name, "WebDAVMount-check-") {
			proxy.ServeHTTP(w, r)
			return
		}
		attempts[name]++
		if name == "changed.txt" && attempts[name] == 1 {
			if err := os.WriteFile(filepath.Join(root, name), []byte("updated remotely"), 0600); err != nil {
				t.Error(err)
			}
		}
		info, err := http.Head(endpoint.String() + r.URL.EscapedPath())
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		info.Body.Close()
		if info.StatusCode != http.StatusOK || info.Header.Get("ETag") != r.Header.Get("If-Match") || r.Header.Get("If-Match") == "" {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if name == "uncertain.txt" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) == 0 {
		t.Fatal("requires an unused drive letter", err)
	}
	service, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer service.close()
	profile, err := service.Save(Profile{Name: "Delete fixture", URL: server.URL, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	local := func(name string) string { return filepath.Join(profile.Drive+"\\", name) }
	stats := func() writableDeleteStatus { return service.writableStats(ctx, profile).Delete }
	remove := func(name string) {
		t.Helper()
		err := os.Remove(local(name))
		t.Logf("Windows result for %s: %v", name, err)
	}
	read := func(name, want string) {
		t.Helper()
		value, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(value) != want {
			t.Fatalf("%s remote bytes: %q (%v)", name, value, err)
		}
	}

	// A warm source cache must not prevent deletion after its handle closes.
	if _, err := os.ReadFile(local("删除 #%.txt")); err != nil {
		t.Fatal(err)
	}
	remove("删除 #%.txt")
	if result := stats(); result.Confirmed != 1 {
		t.Fatalf("no remote confirmation: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(root, "删除 #%.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("file still exists remotely", err)
	}
	if _, err := os.Stat(local("删除 #%.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("file still visible on disk", err)
	}

	remove("changed.txt")
	if result := stats(); result.Conflict != 1 {
		t.Fatalf("no version conflict: %+v", result)
	}
	read("changed.txt", "updated remotely")
	remove("changed.txt")
	read("changed.txt", "updated remotely")

	remove("uncertain.txt")
	if result := stats(); result.Unconfirmed != 1 {
		t.Fatalf("no ambiguous deletion report: %+v", result)
	}
	read("uncertain.txt", "original uncertain.txt")

	writerName, _ := windows.UTF16PtrFromString(local("editing.txt"))
	writer, err := windows.CreateFile(writerName, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	remove("editing.txt")
	windows.CloseHandle(writer)
	read("editing.txt", "original editing.txt")
	if err := os.WriteFile(local("pending.txt"), []byte("local edits"), 0600); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "queued edit stored on disk", func() bool {
		preview, _ := service.WritableCachePreview()
		return preview.Ready == 1 && len(preview.Items) == 1 && preview.Items[0].Path == "pending.txt"
	})
	remove("pending.txt")
	if result := stats(); result.Blocked == 0 {
		t.Fatalf("no report for blocked pending file: %+v", result)
	}
	preview, err := service.WritableCachePreview()
	if err != nil || preview.Ready != 1 || len(preview.Items) != 1 || preview.Items[0].Path != "pending.txt" {
		t.Fatal("pending edit was lost", preview, err)
	}
	read("pending.txt", "original pending.txt")
	remove("folder")
	if info, err := os.Stat(filepath.Join(root, "folder")); err != nil || !info.IsDir() {
		t.Fatal("folder was unexpectedly removed", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"删除 #%.txt", "changed.txt", "uncertain.txt"} {
		if attempts[name] != 1 {
			t.Errorf("%s got %d actual DELETE requests", name, attempts[name])
		}
	}
	for _, name := range []string{"editing.txt", "pending.txt", "folder"} {
		if attempts[name] != 0 {
			t.Errorf("%s reached server DELETE", name)
		}
	}
}

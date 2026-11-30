package desktop

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRetainedCacheClearPreservesRecordUnknownAndCurrentFiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"mountPoints":[]}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	current := filepath.Join(dir, "cache")
	os.MkdirAll(current, 0700)
	os.WriteFile(filepath.Join(current, "keep"), []byte("active"), 0600)
	s := &DesktopService{dir: dir, cacheRoot: current, addr: server.URL, client: server.Client(), done: make(chan struct{})}
	old := filepath.Join(t.TempDir(), s.customCacheDirectoryName())
	os.MkdirAll(filepath.Join(old, "vfs"), 0700)
	os.MkdirAll(filepath.Join(old, "vfsMeta"), 0700)
	os.WriteFile(filepath.Join(old, "vfs", "cache"), []byte("data"), 0600)
	os.WriteFile(filepath.Join(old, "vfsMeta", "index"), []byte("metadata"), 0600)
	os.WriteFile(filepath.Join(old, "notes.txt"), []byte("unrelated"), 0600)
	if err := s.RememberCacheDirectory(old); err != nil {
		t.Fatal(err)
	}
	id := s.CacheHistory().Entries[0].ID
	if err := s.ClearRetainedCache(id); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(old, "notes.txt"), filepath.Join(current, "keep")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("preserved file lost", err)
		}
	}
	for _, name := range []string{"vfs", "vfsMeta"} {
		if _, err := os.Stat(filepath.Join(old, name)); !os.IsNotExist(err) {
			t.Fatal("cache not removed", err)
		}
	}
	if len(s.CacheHistory().Entries) != 1 {
		t.Fatal("record removed")
	}
	if err := s.ClearRetainedCache(id); err != nil {
		t.Fatal("empty cleanup not idempotent", err)
	}
	if err := s.RememberCacheDirectory(current); err != nil {
		t.Fatal(err)
	}
	id = s.CacheHistory().Entries[0].ID
	if err := s.ClearRetainedCache(id); err == nil {
		t.Fatal("active cache cleared")
	}
	if err := s.ClearRetainedCache("unknown"); err == nil {
		t.Fatal("unknown record accepted")
	}
}
func TestRetainedCacheClearPreflightRejectsStructureAndMounts(t *testing.T) {
	var mounted bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if mounted {
			io.WriteString(w, `{"mountPoints":[{"mountPoint":"Z:"}]}`)
		} else {
			io.WriteString(w, `{"mountPoints":[]}`)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	root := filepath.Join(dir, "cache")
	os.MkdirAll(root, 0700)
	s := &DesktopService{dir: dir, cacheRoot: root, addr: server.URL, client: server.Client(), done: make(chan struct{})}
	old := filepath.Join(t.TempDir(), s.customCacheDirectoryName())
	os.MkdirAll(filepath.Join(old, "vfs"), 0700)
	keep := filepath.Join(old, "vfs", "keep")
	os.WriteFile(keep, []byte("must remain"), 0600)
	os.WriteFile(filepath.Join(old, "vfsMeta"), []byte("not a directory"), 0600)
	s.RememberCacheDirectory(old)
	id := s.CacheHistory().Entries[0].ID
	if err := s.ClearRetainedCache(id); err == nil {
		t.Fatal("invalid second subtree accepted")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("deleted before all preflights finished")
	}
	mounted = true
	if err := s.ClearRetainedCache(id); err == nil {
		t.Fatal("mounted cleanup accepted")
	}
	_, finish, _ := s.beginOperation("busy")
	if err := s.ClearRetainedCache(id); err == nil {
		t.Fatal("busy cleanup accepted")
	}
	finish()
}

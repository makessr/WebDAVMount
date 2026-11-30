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
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProtectedRenameWinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_MOVE_ENGINE")
	if engine == "" {
		t.Skip("requires isolated rename candidate")
	}
	root := t.TempDir()
	put := func(name, contents string) error {
		return os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(contents), 0600)
	}
	for _, name := range []string{"正常 已读#%.txt", "source-race.txt", "destination-race.txt", "response-lost.txt", "open-writer.txt", "dirty.txt"} {
		if err := put(name, "original "+name); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"incoming", "archive"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"incoming/跨目录 #%.txt", "incoming/cross-race.txt"} {
		if err := put(name, "original "+name); err != nil {
			t.Fatal(err)
		}
	}
	endpoint, err := url.Parse(startConnectionAcceptanceDAV(t, engine, root, "--dir-cache-time", "0s"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	var mu sync.Mutex
	attempts := make(map[string]int)
	var rejectedWrites atomic.Int64
	var allowDirtyUpload atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		source := strings.TrimPrefix(r.URL.Path, "/")
		scratch := strings.HasPrefix(path.Base(source), "WebDAVMount-move-check-")
		if r.Method == http.MethodPut && source == "dirty.txt" && !allowDirtyUpload.Load() {
			rejectedWrites.Add(1)
			w.WriteHeader(503)
			return
		}
		if r.Method == http.MethodPut && (source == "dirty.txt" || strings.HasPrefix(source, "WebDAVMount-check-")) {
			// The stock test server does not enforce conditional PUT. Provide
			// that part of the protocol so the engine reaches the failed upload.
			if match, absent := r.Header.Get("If-Match"), r.Header.Get("If-None-Match"); match != "" || absent == "*" {
				info, err := http.Head(endpoint.String() + r.URL.EscapedPath())
				if err != nil {
					w.WriteHeader(503)
					return
				}
				info.Body.Close()
				if match != "" && (info.StatusCode != 200 || info.Header.Get("ETag") != match) || absent == "*" && info.StatusCode == 200 {
					w.WriteHeader(412)
					return
				}
			}
		}
		if r.Method != "MOVE" {
			if r.Method == http.MethodDelete && !scratch && !strings.HasPrefix(source, "WebDAVMount-check-") {
				t.Error("received unexpected DELETE for original file")
				w.WriteHeader(405)
				return
			}
			proxy.ServeHTTP(w, r)
			return
		}
		attempts[source]++
		destination, err := url.Parse(r.Header.Get("Destination"))
		if err != nil || destination.Host != r.Host || r.Header.Get("Overwrite") != "F" || r.Header.Get("If-Match") == "" || destination.Path == r.URL.Path {
			t.Error("unsafe MOVE headers")
			w.WriteHeader(400)
			return
		}
		target := strings.TrimPrefix(destination.Path, "/")
		switch source {
		case "source-race.txt":
			if attempts[source] == 1 {
				if err := put(source, "another device changed source"); err != nil {
					t.Error(err)
				}
			}
		case "destination-race.txt", "incoming/cross-race.txt":
			if err := put(target, "another device created target"); err != nil {
				t.Error(err)
			}
		}
		head, err := http.Head(endpoint.String() + r.URL.EscapedPath())
		if err != nil {
			w.WriteHeader(503)
			return
		}
		head.Body.Close()
		if !scratch {
			t.Logf("MOVE %s attempt %d: condition matches current=%v", source, attempts[source], head.Header.Get("ETag") == r.Header.Get("If-Match"))
		}
		if head.StatusCode != http.StatusOK || head.Header.Get("ETag") != r.Header.Get("If-Match") {
			w.WriteHeader(412)
			return
		}
		from, to := filepath.Join(root, filepath.FromSlash(source)), filepath.Join(root, filepath.FromSlash(target))
		old, _ := windows.UTF16PtrFromString(from)
		next, _ := windows.UTF16PtrFromString(to)
		// The native move fails if the target exists. Do not emulate with rename-overwrite.
		if err := windows.MoveFileEx(old, next, 0); err != nil {
			if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
				w.WriteHeader(412)
			} else {
				t.Error(err)
				w.WriteHeader(500)
			}
			return
		}
		if source == "response-lost.txt" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		w.WriteHeader(201)
	}))
	defer server.Close()

	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two unused drive letters are required", err)
	}
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	p, err := s.Save(Profile{Name: "Rename fixture", URL: server.URL, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.MountWritable(p.ID); err != nil {
		t.Fatal(err)
	}
	readonly, err := s.Save(Profile{Name: "Unrelated read-only drive", URL: server.URL, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Mount(readonly.ID); err != nil {
		t.Fatal(err)
	}
	local := func(name string) string { return filepath.Join(p.Drive+"\\", name) }
	validateFile := func(filename, content string) {
		t.Helper()
		got, err := os.ReadFile(filename)
		if err != nil || string(got) != content {
			t.Fatalf("unexpected bytes for %q: %q (%v)", filename, got, err)
		}
	}
	const original, moved = "正常 已读#%.txt", "新名称 %.txt"
	validateFile(local(original), "original "+original)
	if err := os.Rename(local(original), local(moved)); err != nil {
		t.Fatal("normal rename on WinFsp failed", err)
	}
	validateFile(filepath.Join(root, moved), "original "+original)
	validateFile(local(moved), "original "+original)
	if _, err := os.Stat(local(original)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("old mounted name remains visible", err)
	}
	for _, c := range []struct{ from, to, sourceBytes string }{
		{"source-race.txt", "source-new.txt", "another device changed source"},
		{"destination-race.txt", "dest-new.txt", "original destination-race.txt"},
		{"response-lost.txt", "lost-new.txt", ""},
	} {
		if err := os.Rename(local(c.from), local(c.to)); err == nil {
			t.Fatal("unexpected rename success", c.from)
		}
		if c.sourceBytes != "" {
			validateFile(filepath.Join(root, c.from), c.sourceBytes)
		}
	}
	validateFile(local("source-race.txt"), "another device changed source")
	if err := os.Rename(local("source-race.txt"), local("second-attempt.txt")); err == nil {
		t.Fatal("a refresh allowed an unresolved source to be moved again")
	}
	validateFile(filepath.Join(root, "dest-new.txt"), "another device created target")
	validateFile(local("lost-new.txt"), "original response-lost.txt")

	writerName, _ := windows.UTF16PtrFromString(local("open-writer.txt"))
	writer, err := windows.CreateFile(writerName, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	renameErr := os.Rename(local("open-writer.txt"), local("open-new.txt"))
	windows.CloseHandle(writer)
	if renameErr == nil {
		t.Fatal("rename succeeded with open writer")
	}
	validateFile(filepath.Join(root, "open-writer.txt"), "original open-writer.txt")
	if err := os.WriteFile(local("dirty.txt"), []byte("my pending edit"), 0600); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "dirty writeback refused by fixture", func() bool { return rejectedWrites.Load() > 0 })
	if err := os.Rename(local("dirty.txt"), local("dirty-new.txt")); err == nil {
		t.Fatal("rename succeeded with pending writeback")
	}
	validateFile(filepath.Join(root, "dirty.txt"), "original dirty.txt")
	preview, err := s.WritableCachePreview()
	if err != nil || len(preview.Items) != 1 || preview.Items[0].Path != "dirty.txt" || preview.Ready != 1 {
		t.Fatal("pending cached edit was lost or relocated", preview, err)
	}
	status := s.writableStats(ctx, p)
	if !status.Known || status.RenameBlocked != 3 {
		t.Fatalf("wanted three blocked paths, got %+v", status)
	}
	if err := s.RemountWritableForRename(p.ID); !errors.Is(err, errWritableUploads) {
		t.Fatal("pending edits did not block remount", err)
	}
	if status := s.writableStats(ctx, p); status.RenameBlocked != 3 {
		t.Fatalf("refused remount changed protected state: %+v", status)
	}

	mu.Lock()
	for _, name := range []string{original, "source-race.txt", "destination-race.txt", "response-lost.txt"} {
		if attempts[name] != 1 {
			t.Errorf("%q: expected one remote MOVE, got %d", name, attempts[name])
		}
	}
	if attempts["open-writer.txt"] != 0 || attempts["dirty.txt"] != 0 {
		t.Error("opened or dirty file reached remote MOVE")
	}
	mu.Unlock()

	allowDirtyUpload.Store(true)
	waitWritableCondition(t, "successful drain before remount", func() bool {
		got, _ := os.ReadFile(filepath.Join(root, "dirty.txt"))
		return string(got) == "my pending edit" && s.checkWritableUnmount(p) == nil
	})
	if err := s.RemountWritableForRename(p.ID); err != nil {
		t.Fatal("protected remount failed", err)
	}
	if status := s.writableStats(ctx, p); !status.Known || status.RenameBlocked != 0 {
		t.Fatalf("successful remount retained the old limit: %+v", status)
	}
	if err := os.Rename(local("source-race.txt"), local("after-confirmation.txt")); err != nil {
		t.Fatal("confirmed remount did not permit a new rename", err)
	}
	validateFile(filepath.Join(root, "after-confirmation.txt"), "another device changed source")
	validateFile(local("dirty.txt"), "my pending edit")
	validateFile(filepath.Join(readonly.Drive+"\\", "open-writer.txt"), "original open-writer.txt")

	// This candidate adds cross-directory moves alongside protected deletion.
	version, err := s.callContext(ctx, "core/version", nil)
	if err != nil {
		t.Fatal(err)
	}
	if version["version"] != "v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-delete1" &&
		version["version"] != "v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection1" {
		return
	}
	validateFile(local("incoming/跨目录 #%.txt"), "original incoming/跨目录 #%.txt")
	if err := os.Rename(local("incoming/跨目录 #%.txt"), local("archive/跨目录 #%.txt")); err != nil {
		t.Fatal("cross-directory move failed", err)
	}
	validateFile(local("archive/跨目录 #%.txt"), "original incoming/跨目录 #%.txt")
	if _, err := os.Stat(local("incoming/跨目录 #%.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("source directory was not refreshed", err)
	}
	if err := os.Rename(local("incoming/cross-race.txt"), local("archive/cross-race.txt")); err == nil {
		t.Fatal("cross-directory move overwrote a concurrently created target")
	}
	validateFile(local("incoming/cross-race.txt"), "original incoming/cross-race.txt")
	validateFile(local("archive/cross-race.txt"), "another device created target")
	mu.Lock()
	defer mu.Unlock()
	if attempts["incoming/跨目录 #%.txt"] != 1 || attempts["incoming/cross-race.txt"] != 1 {
		t.Fatal("cross-directory MOVE replayed")
	}
	probes := 0
	for name, count := range attempts {
		if strings.HasPrefix(name, "incoming/WebDAVMount-move-check-") {
			probes += count
		}
	}
	if probes != 6 {
		t.Fatalf("expected six source-directory probe MOVE requests, got %d", probes)
	}

}

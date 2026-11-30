package desktop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestProtectedWritableEngineWinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_PROTECTED_ENGINE")
	if engine == "" {
		t.Skip("requires the isolated protected writeback engine")
	}
	root := t.TempDir()
	const filename = "concurrent.txt"
	remote := filepath.Join(root, filename)
	if err := os.WriteFile(remote, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(startConnectionAcceptanceDAV(t, engine, root, "--dir-cache-time", "0s"))
	if err != nil {
		t.Fatal(err)
	}
	target := "/" + filename
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	var gate sync.Mutex
	var race, safeUpdate, conflict atomic.Bool
	var canary atomic.Int64
	const postPutName = "post-put.txt"
	var postPutRace atomic.Bool
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.Request.Method == http.MethodPut && resp.Request.URL.Path == "/"+postPutName &&
			resp.StatusCode >= 200 && resp.StatusCode < 300 && postPutRace.CompareAndSwap(true, false) {
			// A second device replaces the resource before metadata is re-read.
			return os.WriteFile(filepath.Join(root, postPutName), []byte("third-party version after successful PUT"), 0600)
		}
		return nil
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gate.Lock()
		defer gate.Unlock()
		if r.Method == http.MethodPut {
			if r.URL.Path == target && race.CompareAndSwap(true, false) {
				if err := os.WriteFile(remote, []byte("another-device-new-content"), 0600); err != nil {
					t.Error(err)
				}
			}
			head, err := http.Head(endpoint.String() + r.URL.EscapedPath())
			if err != nil {
				w.WriteHeader(503)
				return
			}
			head.Body.Close()
			tag := head.Header.Get("ETag")
			match, none := r.Header.Get("If-Match"), r.Header.Get("If-None-Match")
			if match == "" && none == "" {
				t.Error("PUT had no protected condition")
				w.WriteHeader(400)
				return
			}
			if strings.Contains(r.URL.Path, "WebDAVMount-check-") {
				canary.Add(1)
			}
			if match != "" && (head.StatusCode != 200 || match != tag) || none == "*" && head.StatusCode == 200 {
				if r.URL.Path == target {
					conflict.Store(true)
				}
				w.WriteHeader(412)
				return
			}
			if r.URL.Path == target {
				safeUpdate.Store(true)
			}
		}
		if r.Method == http.MethodDelete && r.URL.Path == target {
			t.Error("original file received a DELETE")
		}
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()

	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two unused letters are required", err)
	}
	stateDir := t.TempDir()
	s, err := newDesktop(stateDir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	p, err := s.Save(Profile{Name: "Protected fixture", URL: server.URL, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.MountWritable(p.ID); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(p.Drive+string(os.PathSeparator), filename)
	if got, err := os.ReadFile(local); err != nil || string(got) != "original" {
		t.Fatal("initial drive read failed", err, string(got))
	}
	if err = os.WriteFile(local, []byte("valid first update"), 0600); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "conditional write with current ETag", func() bool {
		got, _ := os.ReadFile(remote)
		return string(got) == "valid first update" && s.checkWritableUnmount(p) == nil
	})
	if !safeUpdate.Load() || canary.Load() < 3 {
		t.Fatal("server did not verify the first conditional upload")
	}
	race.Store(true)
	const localEdit = "locally edited and preserved"
	if err = os.WriteFile(local, []byte(localEdit), 0600); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "conditional conflict", func() bool {
		return conflict.Load() && s.writableStats(context.Background(), p).Conflicts == 1
	})
	// WinFsp can report delete-on-close acceptance before invoking Unlink.
	// Prove the outcome through the remote bytes and fully exported local edit.
	if err := os.Remove(local); err == nil {
		t.Log("Windows accepted delete-on-close; checking preserved cache and remote bytes")
	}
	if got, err := os.ReadFile(remote); err != nil || string(got) != "another-device-new-content" {
		t.Fatal("server version changed unexpectedly", err, string(got))
	}
	if err = s.Unmount(p.ID); !errors.Is(err, errWritableUploads) {
		t.Fatal("conflicting writeback did not keep the queue", err)
	}
	preview, err := s.WritableCachePreview()
	if err != nil || preview.Ready != 1 || preview.Skipped != 0 || len(preview.Items) != 1 || preview.Items[0].Path != filename {
		t.Fatal("live preview missed the conflicting edit", preview, err)
	}
	destination := filepath.Join(t.TempDir(), "local-conflict.zip")
	s.chooseMountedArchive = func(string) (string, error) { return destination, nil }
	result, err := s.ExportWritableCache()
	if err != nil || result == nil || result.Files != 1 {
		t.Fatal("pending edit could not be exported", result, err)
	}
	if got := readWritebackZip(t, destination)["文件/"+filename]; got != localEdit {
		t.Fatal("exported the wrong local bytes", got)
	}
	sessionEpoch := s.writable.Load().Epoch
	if err = atomicWriteSettings(s.writableEpochPath(p), []byte(randomID())); err != nil {
		t.Fatal(err)
	}
	if err = s.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-s.done
	preview, err = s.WritableCachePreview()
	if err != nil || preview.Ready != 1 || preview.Skipped != 0 || len(preview.Items) != 1 || preview.Items[0].Path != filename {
		t.Fatal("preview must work even when the engine is stopped", preview, err)
	}
	conflict.Store(false)
	waitWritableCondition(t, "Windows releasing the interrupted mount", func() bool {
		return s.checkMountDriveLocked(p) == nil
	})
	if err = s.MountWritable(p.ID); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "same original validator after restart", conflict.Load)
	if s.writable.Load().Epoch != sessionEpoch {
		t.Fatal("interrupted retirement switched the still-active cache")
	}
	if got, err := os.ReadFile(remote); err != nil || string(got) != "another-device-new-content" {
		t.Fatal("recovery overwrote the remote version", err, string(got))
	}
	postPutRace.Store(true)
	if err = os.WriteFile(filepath.Join(p.Drive+string(os.PathSeparator), postPutName), []byte("my new file"), 0600); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "a second conflict announced after successful PUT", func() bool {
		data, _ := os.ReadFile(filepath.Join(root, postPutName))
		return string(data) == "third-party version after successful PUT" &&
			s.writableStats(context.Background(), p).Conflicts == 2
	})
	preview, err = s.WritableCachePreview()
	if err != nil || preview.Ready != 2 || preview.Skipped != 0 || len(preview.Items) != 2 {
		t.Fatal("preview must retain both edits", preview, err)
	}
	postPutExport := filepath.Join(t.TempDir(), "post-put.zip")
	s.chooseMountedArchive = func(string) (string, error) { return postPutExport, nil }
	if result, err := s.ExportWritableCache(); err != nil || result == nil || result.Files != 2 {
		t.Fatal("successful PUT with ambiguous newest version must retain both edits", result, err)
	}
	if got := readWritebackZip(t, postPutExport)["文件/"+postPutName]; got != "my new file" {
		t.Fatal("post-PUT conflict lost the local bytes", got)
	}

	readonly, err := s.Save(Profile{Name: "Unrelated readonly mount", URL: server.URL, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Mount(readonly.ID); err != nil {
		t.Fatal(err)
	}
	s.chooseMountedArchive = func(string) (string, error) { return "", nil }
	if result, err := s.ArchiveWritableSession(); err != nil || result != nil || s.writable.Load() == nil {
		t.Fatal("cancelling the location dialog changed the writable session", result, err)
	}

	archived := filepath.Join(t.TempDir(), "archived-edits.zip")
	s.chooseMountedArchive = func(string) (string, error) { return archived, nil }
	result, err = s.ArchiveWritableSession()
	if err != nil || result == nil || result.Files != 2 || s.writable.Load() != nil {
		t.Fatal("unable to end the conflicted session", result, err)
	}
	files := readWritebackZip(t, archived)
	if files["文件/"+filename] != localEdit || files["文件/"+postPutName] != "my new file" {
		t.Fatal("retirement archive did not preserve both original edits")
	}
	raw := filepath.Join(s.cacheRoot, "vfs", writableProfile(p, sessionEpoch).ID, postPutName)
	if got, err := os.ReadFile(raw); err != nil || string(got) != "my new file" {
		t.Fatal("retirement changed raw cache", err)
	}
	if _, err = os.Stat(filepath.Join(s.dir, writableJournal)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("active journal remains after retirement", err)
	}
	epoch, err := s.readWritableEpoch(p)
	if err != nil || !validWritableEpoch(epoch) || epoch == sessionEpoch {
		t.Fatal("retirement did not reserve a fresh cache generation", epoch, err)
	}
	if _, err = os.Stat(filepath.Join(s.dir, "writable-retired-"+epoch+".enc")); err != nil {
		t.Fatal("original encrypted journal was not retained", err)
	}
	if _, err = os.Stat(readonly.Drive + string(os.PathSeparator)); err != nil {
		t.Fatal("unrelated readonly drive was removed", err)
	}
	if err = s.MountWritable(p.ID); err != nil {
		t.Fatal("the same drive could not start a new writable session", err)
	}
	if s.writable.Load().Epoch != epoch {
		t.Fatal("new writable session reused the archived cache")
	}
	if err = s.Unmount(p.ID); err != nil {
		t.Fatal("the newly mounted drive still had pending work", err)
	}
	if err = s.Unmount(readonly.ID); err != nil {
		t.Fatal(err)
	}
}

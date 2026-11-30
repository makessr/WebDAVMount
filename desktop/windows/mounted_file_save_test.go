package desktop

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMountedFileSaveNoOverwriteOrPartialPublication(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "source.txt")
	data := bytes.Repeat([]byte("local fixture"), 60000)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"cancel", "late conflict", "success"} {
		t.Run(mode, func(t *testing.T) {
			source, err := os.Open(src)
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			info, err := source.Stat()
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			destination := filepath.Join(dir, "saved.txt")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var progress int64
			err = saveMountedFileCopy(ctx, source, info, destination, func(count int64) {
				if progress == 0 {
					switch mode {
					case "cancel":
						cancel()
					case "late conflict":
						if err := os.WriteFile(destination, []byte("existing"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
				progress = count
			})
			entries, listErr := os.ReadDir(dir)
			if listErr != nil {
				t.Fatal(listErr)
			}
			for _, entry := range entries {
				if entry.Name() != "saved.txt" {
					t.Fatal("partial file remained", entry.Name())
				}
			}
			got, readErr := os.ReadFile(destination)
			switch mode {
			case "cancel":
				if err == nil || err.Error() != "操作已取消" || !os.IsNotExist(readErr) {
					t.Fatal(err, readErr)
				}
			case "late conflict":
				if err == nil || !strings.Contains(err.Error(), "已存在") || readErr != nil || string(got) != "existing" {
					t.Fatal(err, readErr, string(got))
				}
			case "success":
				if err != nil || readErr != nil || !bytes.Equal(got, data) || progress != int64(len(data)) {
					t.Fatal(err, readErr, progress)
				}
			}
		})
	}
}

func TestMountedFileSaveWinFsp(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	s := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 1 {
		t.Fatal("an unused drive is required", err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "中文目录")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const filename = "月度资料.txt"
	data := bytes.Repeat([]byte("只读文件"), 100000)
	source := filepath.Join(dir, filename)
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	const retryName = "待重试.txt"
	if err := os.WriteFile(filepath.Join(dir, retryName), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "子目录", "空目录"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "子目录", "空文件"), []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "已有.txt"), []byte("remote"), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(startConnectionAcceptanceDAV(t, s.cmd.Path, root))
	if err != nil {
		t.Fatal(err)
	}
	var blockRetryFile atomic.Bool
	blockRetryFile.Store(true)
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/"+retryName) && blockRetryFile.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()
	p, err := s.Save(Profile{Name: "测试网盘", Drive: drives[0], URL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "副本.txt")
	chosen := ""
	s.chooseMountedFile = func(name string) (string, error) {
		chosen = name
		return destination, nil
	}
	remote := "中文目录/" + filename
	if _, err := s.SaveMountedFile(p.ID, remote); err == nil || !strings.Contains(err.Error(), "先挂载") {
		t.Fatal("unmounted source was accepted", err)
	}
	if err := s.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMountedFile(p.ID, remote+":stream"); err == nil {
		t.Fatal("alternate data stream was accepted")
	}
	if got, err := s.SaveMountedFile(p.ID, remote); err != nil || got != destination || chosen != filename {
		t.Fatal(got, chosen, err)
	}
	if got, err := os.ReadFile(destination); err != nil || !bytes.Equal(got, data) {
		t.Fatal("copy differs from source", err)
	}
	if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, data) {
		t.Fatal("remote source changed", err)
	}
	if _, err := s.SaveMountedFile(p.ID, remote); err == nil {
		t.Fatal("existing destination was accepted")
	}
	if status := s.MountedFileSaveProgress(); status.Active || status.Bytes != int64(len(data)) || status.Total != int64(len(data)) {
		t.Fatal(status)
	}
	s.chooseMountedFile = func(string) (string, error) { return p.Drive + `\另存.txt`, nil }
	if _, err := s.SaveMountedFile(p.ID, remote); err == nil || !strings.Contains(err.Error(), "本机目录") {
		t.Fatal("mounted destination was accepted", err)
	}

	batchFolder := t.TempDir()
	s.chooseMountedSaveFolder = func() (string, error) { return batchFolder, nil }
	skipped := filepath.Join(batchFolder, "已有.txt")
	if err := os.WriteFile(skipped, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := s.SaveMountedFiles(p.ID, []string{"中文目录/已有.txt", "中文目录/" + retryName, remote})
	if err != nil {
		t.Fatal(err)
	}
	if result.Folder != batchFolder || len(result.Items) != 3 ||
		result.Items[0].State != "skipped" || result.Items[1].State != "failed" || result.Items[2].State != "saved" {
		t.Fatal(result)
	}
	if got, err := os.ReadFile(skipped); err != nil || string(got) != "existing" {
		t.Fatal("batch altered existing file", err)
	}
	if got, err := os.ReadFile(filepath.Join(batchFolder, filename)); err != nil || !bytes.Equal(got, data) {
		t.Fatal("batch copy differs from source", err)
	}
	store, err := os.ReadFile(filepath.Join(s.dir, mountedSaveHistoryFile))
	if err != nil || bytes.Contains(store, []byte(filename)) || bytes.Contains(store, []byte(batchFolder)) {
		t.Fatal("history missing or contains visible metadata", err)
	}
	if err := s.Unmount(p.ID); err != nil {
		t.Fatal(err)
	}
	engine := s.cmd.Path
	s.close()
	reopened, err := newDesktop(s.dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	report := reopened.MountedSaveHistory()
	if report.Warning != "" || len(report.Entries) != 1 || report.Entries[0].ID != result.RecordID ||
		!report.Entries[0].SourceMatches || report.Entries[0].RetryCount != 1 {
		t.Fatal(report)
	}
	retryFolder := t.TempDir()
	reopened.chooseMountedSaveFolder = func() (string, error) { return "", nil }
	if cancelled, err := reopened.RetryMountedFileBatch(result.RecordID); err != nil || cancelled != nil {
		t.Fatal(cancelled, err)
	}
	blockRetryFile.Store(false)
	if err := reopened.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	reopened.chooseMountedSaveFolder = func() (string, error) { return retryFolder, nil }
	retry, err := reopened.RetryMountedFileBatch(result.RecordID)
	if err != nil || len(retry.Items) != 1 || retry.Items[0].Name != retryName || retry.Items[0].State != "saved" {
		t.Fatal(retry, err)
	}
	if persisted := (&DesktopService{dir: s.dir}).MountedSaveHistory(); len(persisted.Entries) != 2 || !persisted.Entries[1].Retried {
		t.Fatal(persisted)
	}
	if err := reopened.ClearMountedSaveHistory(); err != nil {
		t.Fatal(err)
	}
	if cleared := (&DesktopService{dir: s.dir}).MountedSaveHistory(); len(cleared.Entries) != 0 || cleared.Warning != "" {
		t.Fatal(cleared)
	}
	if got, err := os.ReadFile(filepath.Join(retryFolder, retryName)); err != nil || !bytes.Equal(got, data) {
		t.Fatal("clearing history affected saved bytes", err)
	}
	archive := filepath.Join(t.TempDir(), "中文副本.zip")
	reopened.chooseMountedArchive = func(name string) (string, error) {
		if name != "中文目录.zip" {
			t.Fatal("unexpected ZIP file suggestion", name)
		}
		return archive, nil
	}
	if got, err := reopened.SaveMountedFolderArchive(p.ID, "中文目录"); err != nil || got != archive {
		t.Fatal(got, err)
	}
	assertMountedZipContents(t, archive, map[string][]byte{
		"中文目录/": nil, "中文目录/子目录/": nil, "中文目录/子目录/空目录/": nil, "中文目录/子目录/空文件": {},
		"中文目录/" + filename: data, "中文目录/" + retryName: data, "中文目录/已有.txt": []byte("remote"),
	})
	if _, err := reopened.SaveMountedFolderArchive(p.ID, "中文目录"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatal("archive overwrite not refused", err)
	}
}

func TestMountedFileBatchHistoryPreservesUnreadableFile(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	filename := filepath.Join(s.dir, mountedSaveHistoryFile)
	if err := os.WriteFile(filename, []byte("unreadable"), 0600); err != nil {
		t.Fatal(err)
	}
	s.recordMountedSaveLocked(Profile{ID: "test"}, []string{"a.txt"},
		&MountedFileBatchResult{Folder: t.TempDir(), Items: []MountedFileSaveResult{{Name: "a.txt", State: "saved"}}}, "", nil)
	if report := s.MountedSaveHistory(); report.Warning == "" || len(report.Entries) != 1 {
		t.Fatal(report)
	}
	if raw, err := os.ReadFile(filename); err != nil || string(raw) != "unreadable" {
		t.Fatal("unreadable file was replaced", err)
	}
}

func TestMountedFileBatchHistoryOpenAndForget(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	folder := filepath.Join(t.TempDir(), "批量另存")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(folder, "report.txt")
	if err := os.WriteFile(filename, []byte("saved data"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := mountedSaveFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := migrationFileIdentity(dir)
	dir.Close()
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{ID: "fixture"}
	legacy := &MountedFileBatchResult{Folder: folder, Items: []MountedFileSaveResult{{Name: "report.txt", State: "saved"}}}
	current := &MountedFileBatchResult{Folder: folder, Items: legacy.Items}
	s.recordMountedSaveLocked(p, []string{"report.txt"}, legacy, "", nil)
	s.recordMountedSaveLocked(p, []string{"report.txt"}, current, "", &identity)

	reopened := &DesktopService{dir: s.dir}
	opened := ""
	reopened.openDirectory = func(path string) error { opened = path; return nil }
	for _, id := range []string{legacy.RecordID, current.RecordID} {
		opened = ""
		if err := reopened.OpenMountedSaveFolder(id); err != nil || opened != folder {
			t.Fatal(opened, err)
		}
	}
	moved := folder + "-moved"
	if err := os.Rename(folder, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	opened = ""
	if err := reopened.OpenMountedSaveFolder(current.RecordID); err == nil || opened != "" {
		t.Fatal("opened a replacement directory", err)
	}
	if err := reopened.ForgetMountedSaveRecord(current.RecordID); err != nil {
		t.Fatal(err)
	}
	entries := (&DesktopService{dir: s.dir}).MountedSaveHistory().Entries
	if len(entries) != 1 || entries[0].ID != legacy.RecordID {
		t.Fatal(entries)
	}
	if data, err := os.ReadFile(filepath.Join(moved, "report.txt")); err != nil || string(data) != "saved data" {
		t.Fatal("forget changed the saved file", err)
	}
}

func TestMountedFileBatchValidatesSelectionBeforeChoosingFolder(t *testing.T) {
	s := &DesktopService{chooseMountedSaveFolder: func() (string, error) {
		t.Fatal("invalid selection reached the folder dialog")
		return "", nil
	}}
	for _, paths := range [][]string{nil, {"a", "a"}, {"", "a"}, {"a", "directory/b"}, {"directory/../a"}, {"a:stream"}, make([]string, 101)} {
		if _, err := s.SaveMountedFiles("id", paths); err == nil {
			t.Fatalf("accepted %q", paths)
		}
	}
}

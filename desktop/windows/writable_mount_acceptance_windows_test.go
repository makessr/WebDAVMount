package desktop

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWritableWebDAVWinFsp(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_WRITABLE_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated writable mount acceptance")
	}
	s := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two unused drives are required", err)
	}
	root := t.TempDir()
	endpoint, err := url.Parse(startConnectionAcceptanceDAV(t, s.cmd.Path, root, "--dir-cache-time", "0s"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	var rejectWrites atomic.Bool
	var rejected atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rejectWrites.Load() && r.Method == http.MethodPut {
			rejected.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodPut {
			head, err := http.Head(endpoint.String() + r.URL.EscapedPath())
			if err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			head.Body.Close()
			tag, absent := r.Header.Get("If-Match"), r.Header.Get("If-None-Match")
			if tag != "" && (head.StatusCode != 200 || tag != head.Header.Get("ETag")) || absent == "*" && head.StatusCode == 200 {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			if tag == "" && absent != "*" {
				t.Error("unconditional PUT received")
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()
	p, err := s.Save(Profile{Name: "Writable DAV fixture", URL: server.URL, Drive: drives[0], AutoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	readonly, err := s.Save(Profile{Name: "Other readonly DAV", URL: server.URL, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	drive := p.Drive + string(os.PathSeparator)
	const file = "可写挂载测试.txt"
	if err = os.WriteFile(filepath.Join(drive, file), []byte("must fail"), 0600); err == nil {
		t.Fatal("default mount unexpectedly allowed writing")
	}
	if err = s.Unmount(p.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Mount(readonly.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.MountWritable(p.ID); err != nil {
		t.Fatal(err)
	}
	state, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	status, ok := state["writableStatus"].(writableStatus)
	if session, _ := state["writableProfile"].(string); session != p.ID || !ok || !status.Known {
		t.Fatalf("writable mount status did not resolve: %v", state)
	}
	if err = os.WriteFile(filepath.Join(readonly.Drive+string(os.PathSeparator), file), []byte("must fail"), 0600); err == nil {
		t.Fatal("other mounted drive unexpectedly allowed writing")
	}
	if err = s.Unmount(readonly.ID); err != nil {
		t.Fatal(err)
	}

	rejectWrites.Store(true)
	payload := bytes.Repeat([]byte("断网后继续上传的文件\n"), 1024)
	fullPath := filepath.Join(drive, file)
	f, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(payload); err != nil {
		f.Close()
		t.Fatal(err)
	}
	defer f.Close()
	verifyWritableWatchdogDefers(t, s)
	unmountErr := s.Unmount(p.ID)
	err = f.Close()
	if !errors.Is(unmountErr, errWritableUploads) || err != nil {
		t.Fatalf("open edited file guard: %v; closing file: %v", unmountErr, err)
	}
	waitWritableCondition(t, "an attempted remote upload", func() bool { return rejected.Load() > 0 })
	if err = s.Unmount(p.ID); !errors.Is(err, errWritableUploads) {
		t.Fatalf("pending write must block unmount: %v", err)
	}
	if err = s.Exit(); !errors.Is(err, errWritableSession) {
		t.Fatalf("pending write must block explicit exit: %v", err)
	}
	if err = s.cacheIdle(); !errors.Is(err, errWritableSession) {
		t.Fatalf("pending write must guard cache: %v", err)
	}
	exportRoot := t.TempDir()
	verifyExport := func(name string) {
		t.Helper()
		filename := filepath.Join(exportRoot, name)
		s.chooseMountedArchive = func(string) (string, error) { return filename, nil }
		result, err := s.ExportWritableCache()
		if err != nil || result == nil || result.Path != filename || result.Files != 1 || result.Skipped != 0 {
			t.Fatalf("could not export pending write: %+v, %v", result, err)
		}
		zipFiles := readWritebackZip(t, filename)
		if zipFiles["文件/"+file] != string(payload) {
			t.Fatal("exported bytes did not match pending writer data")
		}
		if s.writable.Load() == nil {
			t.Fatal("export cleared the writable session")
		}
		if _, err := os.Stat(filepath.Join(root, file)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("local export modified the remote state: %v", err)
		}
	}
	verifyExport("仍在挂载.zip")
	if err = s.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-s.done
	verifyExport("引擎已停止.zip")
	if err = s.Delete(p.ID); err == nil {
		t.Fatal("pending write allowed deleting the connection")
	}
	reopened := &DesktopService{dir: s.dir}
	reopened.loadWritableSession()
	if reopened.writable.Load() == nil {
		t.Fatal("writable journal was not loaded on startup")
	}
	waitWritableCondition(t, "the drive letter to be released", func() bool {
		return s.checkMountDriveLocked(p) == nil
	})
	if err = s.Mount(p.ID); err == nil {
		t.Fatal("read-only path silently replaced a pending writable session")
	}
	orphan := filepath.Join(s.cacheRoot, "vfs", writableProfile(p, s.writable.Load().Epoch).ID, "待保全.bin")
	orphanPayload := []byte("索引缺失时保留缓存原件")
	if err = os.WriteFile(orphan, orphanPayload, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.MountWritable(p.ID); !errors.Is(err, errWritableCachePair) {
		t.Fatalf("unsafe replay did not stop before opening the cache: %v", err)
	}
	kept, err := os.ReadFile(orphan)
	if err != nil || !bytes.Equal(kept, orphanPayload) {
		t.Fatal("orphaned cache file was modified", err)
	}
	if s.writable.Load() == nil {
		t.Fatal("blocked recovery failed to preserve the journal")
	}
	if err = os.Remove(orphan); err != nil {
		t.Fatal(err)
	}
	rejectWrites.Store(false)
	if err = s.MountWritable(p.ID); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "exact bytes written to the remote after restart", func() bool {
		received, _ := os.ReadFile(filepath.Join(root, file))
		return bytes.Equal(received, payload)
	})
	waitWritableCondition(t, "completed uploads to permit unmount", func() bool {
		err = s.checkWritableUnmount(p)
		return err == nil
	})
	edited := []byte("替换文件内容")
	rejectWrites.Store(true)
	rejectedBeforeEdit := rejected.Load()
	if err = os.WriteFile(fullPath, edited, 0600); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "temporary write failure during an active mount", func() bool {
		return rejected.Load() > rejectedBeforeEdit
	})
	rejectWrites.Store(false)
	waitWritableCondition(t, "automatic upload retry to replace the existing file", func() bool {
		received, _ := os.ReadFile(filepath.Join(root, file))
		return bytes.Equal(received, edited) && s.checkWritableUnmount(p) == nil
	})
	const renamed = "远端重命名.txt"
	_ = os.Rename(fullPath, filepath.Join(drive, renamed))
	_ = os.Remove(fullPath)
	if remote, err := os.ReadFile(filepath.Join(root, file)); err != nil || !bytes.Equal(remote, edited) {
		t.Fatal("protected rename/delete changed the remote", err)
	}
	if _, err := os.Stat(filepath.Join(root, renamed)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("protected rename created a new entry")
	}
	if err = s.Unmount(p.ID); err != nil {
		t.Fatal(err)
	}
	if s.writable.Load() != nil {
		t.Fatal("clean unmount kept a pending writable session")
	}
	if err = s.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(fullPath, payload, 0600); err == nil {
		t.Fatal("mount after the writable session did not revert to read-only")
	}
	if err = s.Unmount(p.ID); err != nil {
		t.Fatal(err)
	}
}

func verifyWritableWatchdogDefers(t *testing.T, s *DesktopService) {
	t.Helper()
	if _, err := s.SaveAutoRecovery(true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMaintenance(MaintenanceSettings{EngineWatchdog: true}); err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(s.cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	ntdll := windows.NewLazySystemDLL("ntdll.dll")
	if status, _, _ := ntdll.NewProc("NtSuspendProcess").Call(uintptr(handle)); status != 0 {
		t.Fatalf("could not suspend the fixture engine: %x", status)
	}
	defer func() {
		if status, _, _ := ntdll.NewProc("NtResumeProcess").Call(uintptr(handle)); status != 0 {
			t.Errorf("could not resume the fixture engine: %x", status)
		}
	}()
	s.maintenance.timeout = 30 * time.Millisecond
	now := time.Now()
	for i := range 4 {
		s.maintenanceTick(now.Add(time.Duration(i) * 15 * time.Second))
	}
	if !s.engineOnline() || !strings.Contains(s.MaintenanceInfo().WatchdogMessage, "保护可写") {
		t.Fatal("watchdog did not defer restart while the WinFsp file handle was open")
	}
	view, err := s.Snapshot()
	session := s.writable.Load()
	if err != nil || session == nil || view["engineOnline"] != true || view["mountStateUnknown"] != true ||
		view["writableProfile"] != session.ID || len(view["mounts"].([]any)) != 0 {
		t.Fatalf("unresponsive engine did not preserve local session information: %+v, %v", view, err)
	}
	t.Log("watchdog kept the suspended engine alive while a writable WinFsp file was open")
}

func waitWritableCondition(t *testing.T, operation string, condition func() bool) {
	t.Helper()
	for until := time.Now().Add(45 * time.Second); time.Now().Before(until); {
		if condition() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("timed out waiting for " + operation)
}

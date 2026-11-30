package desktop

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBatchCancelOperationFinishesCurrentAndSkipsRest(t *testing.T) {
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Skip("needs a free drive letter")
	}
	s := &DesktopService{done: make(chan struct{}), profiles: []Profile{{ID: "a", Drive: drive}, {ID: "b", Drive: drive}, {ID: "c", Drive: drive}}}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/mount/listmounts" {
			w.Write([]byte(`{"mountPoints":[]}`))
			return
		}
		s.CancelOperation()
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	s.addr = server.URL
	s.client = server.Client()
	report, err := s.MountAll()
	if err != nil {
		t.Fatal(err)
	}
	if !report.Cancelled || report.Items[0].State != "success" || report.Items[1].State != "cancelled" || report.Items[2].State != "cancelled" || len(requests) != 2 {
		t.Fatal(report, requests)
	}
	if !s.desired["a"] || s.desired["b"] || s.opCancel != nil {
		t.Fatal("cancellation lost result or operation was not released")
	}
	_, finish, err := s.beginOperation("browse")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.MountAll(); err == nil {
		t.Fatal("overlapping batch accepted")
	}
	finish()
}

func TestPrepareBatchGUIFixture(t *testing.T) {
	dir := os.Getenv("WEBDAVMOUNT_BATCH_GUI_FIXTURE")
	if dir == "" {
		t.Skip("opt-in isolated GUI fixture")
	}
	engine, _ := filepath.Abs("bin/rclone.exe")
	s, err := newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if len(s.profiles) != 0 {
		t.Fatal("fixture must be empty")
	}
	drives := strings.Split(os.Getenv("WEBDAVMOUNT_BATCH_GUI_DRIVES"), ",")
	if len(drives) != 2 {
		t.Fatal("two test letters required")
	}
	for i, d := range []string{drives[0], drives[0], drives[1]} {
		if _, err = s.Save(Profile{Name: []string{"批量测试甲", "盘符冲突测试", "批量测试乙"}[i], URL: os.Getenv("WEBDAVMOUNT_BATCH_GUI_URL"), Drive: d}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConnectionBatchCancellationAndSafeResults(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	profiles := []Profile{{ID: "a", Name: "first", Password: "do-not-return"}, {ID: "b"}, {ID: "c"}}
	calls := 0
	report := runConnectionBatch(ctx, profiles, func(p Profile) (string, string) { calls++; cancel(); return "success", "done" })
	if calls != 1 || !report.Cancelled || len(report.Items) != 3 || report.Items[0].State != "success" || report.Items[1].State != "cancelled" || report.Items[2].State != "cancelled" {
		t.Fatal(report, calls)
	}
	data, _ := json.Marshal(report)
	if strings.Contains(string(data), "do-not-return") {
		t.Fatal("result leaked password")
	}
	empty := runConnectionBatch(context.Background(), nil, func(Profile) (string, string) { t.Fatal("empty batch ran an action"); return "", "" })
	if empty.Items == nil || empty.Cancelled {
		t.Fatal(empty)
	}
}
func TestBatchActualMountIsolationAndUnmount(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("needs rclone")
	}
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "batch.txt"), []byte("read-only-batch"), 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	server := exec.Command(engine, "serve", "webdav", source, "--addr", addr)
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	ready := false
	for i := 0; i < 50; i++ {
		c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("fixture not ready")
	}
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	drives := []string{}
	for c := 'Z'; c >= 'D' && len(drives) < 2; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drives = append(drives, d)
		}
	}
	if len(drives) != 2 {
		t.Fatal("needs two free drive letters")
	}
	for i, d := range []string{drives[0], drives[0], drives[1]} {
		if _, err = s.Save(Profile{Name: []string{"first", "conflict", "last"}[i], URL: "http://" + addr, Drive: d}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.MountAll()
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"success", "failed", "success"} {
		if first.Items[i].State != want {
			t.Fatal(first)
		}
	}
	// A middle conflict must not stop the later healthy connection.
	for _, drive := range drives {
		data, e := os.ReadFile(drive + `\batch.txt`)
		if e != nil || string(data) != "read-only-batch" {
			t.Fatal(string(data), e)
		}
		if e = os.WriteFile(drive+`\must-not-exist.txt`, []byte("write"), 0600); e == nil {
			t.Fatal("batch mount was writable")
		}
	}
	repeated, err := s.MountAll()
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"skipped", "failed", "skipped"} {
		if repeated.Items[i].State != want {
			t.Fatal(repeated)
		}
	}
	if err = s.Unmount(s.profiles[1].ID); err == nil {
		t.Fatal("wrong connection unmounted another profile's drive")
	}
	if data, e := os.ReadFile(drives[0] + `\batch.txt`); e != nil || string(data) != "read-only-batch" {
		t.Fatal("wrong unmount changed owner mount", e)
	}
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range snapshot["mounts"].([]map[string]any) {
		seen[m["ProfileID"].(string)] = true
	}
	if !seen[s.profiles[0].ID] || !seen[s.profiles[2].ID] || seen[s.profiles[1].ID] {
		t.Fatal("snapshot assigned wrong connection", seen)
	}
	if err = s.ensureUnmounted(s.profiles[0]); err == nil {
		t.Fatal("mounted owner editable")
	}
	conflict := s.profiles[1]
	conflict.Name = "edited conflict"
	if _, err = s.Save(conflict); err != nil {
		t.Fatal("unmounted conflict could not be edited", err)
	}
	if data, e := os.ReadFile(drives[0] + `\batch.txt`); e != nil || string(data) != "read-only-batch" {
		t.Fatal("editing conflict affected owner", e)
	}
	removed, err := s.UnmountAll()
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"success", "skipped", "success"} {
		if removed.Items[i].State != want {
			t.Fatal(removed)
		}
	}
	for _, drive := range drives {
		if _, e := os.Stat(drive + `\`); !os.IsNotExist(e) {
			t.Fatal("drive not released", drive, e)
		}
	}
	again, err := s.UnmountAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range again.Items {
		if item.State != "skipped" {
			t.Fatal(again)
		}
	}
	if len(s.desired) != 0 {
		t.Fatal("manual bulk unmount retained recovery intent")
	}
	if _, err = os.Stat(filepath.Join(source, "must-not-exist.txt")); !os.IsNotExist(err) {
		t.Fatal("remote data changed")
	}
	s.startupMu.Lock()
	s.startupActive = true
	s.startupMu.Unlock()
	if _, err = s.MountAll(); err == nil {
		t.Fatal("startup conflict accepted")
	}
	s.startupMu.Lock()
	s.startupActive = false
	s.startupMu.Unlock()
	s.cmd.Process.Kill()
	<-s.done
	if _, err = s.MountAll(); err == nil {
		t.Fatal("offline engine accepted")
	}
}

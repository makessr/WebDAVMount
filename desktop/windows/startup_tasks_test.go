package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"golang.org/x/sys/windows"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func startupTaskDrive(t *testing.T) string {
	t.Helper()
	mask, e := windows.GetLogicalDrives()
	if e != nil {
		t.Fatal(e)
	}
	for c := 'Z'; c >= 'D'; c-- {
		drive := string(c) + ":"
		if mask&(1<<uint(c-'A')) == 0 {
			if _, e := os.Stat(drive + `\`); os.IsNotExist(e) {
				return drive
			}
		}
	}
	t.Skip("requires free drive")
	return ""
}

func TestStartupTaskRealEngineRetryAndNoRemountAfterManualUnmount(t *testing.T) {
	s := migrationTestDesktop(t)
	drive := startupTaskDrive(t)
	fixture := t.TempDir()
	source := filepath.Join(fixture, "启动任务.txt")
	data := []byte("synthetic startup retry read")
	if e := os.WriteFile(source, data, 0600); e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := ln.Addr().String()
	ln.Close()
	engine, _ := filepath.Abs("bin/rclone.exe")
	server := exec.Command(engine, "serve", "webdav", fixture, "--addr", address)
	if e = server.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	for i := 0; i < 60; i++ {
		c, e := net.DialTimeout("tcp", address, time.Millisecond*50)
		if e == nil {
			c.Close()
			break
		}
		time.Sleep(time.Millisecond * 50)
	}
	p, e := s.Save(Profile{Name: "启动恢复", URL: "http://" + address, Drive: drive, AutoMount: true})
	if e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	if e != nil {
		t.Fatal(e)
	}
	s.startupProfiles = []Profile{{ID: p.ID, Name: p.Name, Drive: p.Drive, AutoMount: true}}
	s.startupStates = map[string]StartupState{p.ID: {"failed", "synthetic initial failure"}}
	report, e := s.RetryFailedStartupMounts()
	if e != nil || len(report.Items) != 1 || report.Items[0].State != "success" {
		t.Fatal(report, e)
	}
	read, e := os.ReadFile(drive + `\启动任务.txt`)
	if e != nil || string(read) != string(data) {
		t.Fatal("real read failed", e)
	}
	if e = s.Unmount(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.RetryFailedStartupMounts(); e == nil {
		t.Fatal("successful task retried after manual unmount")
	}
	if _, e = os.Stat(drive + `\`); !os.IsNotExist(e) {
		t.Fatal("manual unmount was undone", e)
	}
	after, e := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	if e != nil || sha256.Sum256(before) != sha256.Sum256(after) {
		t.Fatal("retry rewrote configuration", e)
	}
	actual, e := os.ReadFile(source)
	if e != nil || string(actual) != string(data) {
		t.Fatal("source changed", e)
	}
}

func TestStartupTaskCancellationMarksRemainderAndKeepsCompleted(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	s := &DesktopService{done: make(chan struct{})}
	drive := startupTaskDrive(t)
	s.profiles = []Profile{{ID: "first", Name: "成功", Password: "synthetic-private", Drive: drive, AutoMount: true}, {ID: "slow", Name: "慢", Drive: drive, AutoMount: true}, {ID: "later", Name: "后续", Drive: drive, AutoMount: true}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			FS string `json:"fs"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if body.FS == "slow:" {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				t.Error("stop cancelled the in-flight native request")
			}
		}
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	s.addr = server.URL
	s.client = server.Client()
	s.startAutoMount()
	select {
	case <-entered:
	case <-time.After(time.Second * 3):
		t.Fatal("slow task not reached")
	}
	report := s.StartupMountTasks()
	encoded, _ := json.Marshal(report)
	if strings.Contains(string(encoded), "synthetic-private") || !report.Active || len(report.Items) != 3 {
		t.Fatal(report)
	}
	s.CancelStartupMount()
	if state := s.StartupMountTasks(); !state.Active || !state.Stopping {
		t.Fatal("stop status missing", state)
	}
	select {
	case <-s.startupDone:
		t.Fatal("native task was interrupted")
	default:
	}
	unblock()
	select {
	case <-s.startupDone:
	case <-time.After(time.Second):
		t.Fatal("cancel did not stop pending tasks")
	}
	report = s.StartupMountTasks()
	if report.Active || report.Items[0].State != "mounted" || report.Items[1].State != "mounted" || report.Items[2].State != "cancelled" {
		t.Fatal(report)
	}
	if !s.desired["first"] || s.desired["later"] {
		t.Fatal("completed result lost or queued task mounted")
	}
}

func TestStartupTaskRetryScopeOwnershipAndCancellation(t *testing.T) {
	for _, mode := range []string{"normal", "cancel", "owned", "other-owner"} {
		t.Run(mode, func(t *testing.T) {
			drive := startupTaskDrive(t)
			s := &DesktopService{dir: t.TempDir(), done: make(chan struct{})}
			s.profiles = []Profile{{ID: "failed", Name: "失败项", Drive: drive, AutoMount: true}, {ID: "cancelled", Name: "已停止项", Drive: drive, AutoMount: true}, {ID: "success", Name: "先前成功后手动卸载", Drive: drive, AutoMount: true}, {ID: "disabled", Name: "关闭自动", Drive: drive, AutoMount: false}, {ID: "new", Name: "从未启动", Drive: drive, AutoMount: true}}
			s.startupProfiles = append([]Profile(nil), s.profiles[:4]...)
			s.startupProfiles = append(s.startupProfiles, Profile{ID: "deleted", Name: "已删除", Drive: drive, AutoMount: true})
			s.startupStates = map[string]StartupState{"failed": {"failed", "old"}, "cancelled": {"cancelled", "old"}, "success": {"mounted", "old"}, "disabled": {"failed", "old"}, "deleted": {"failed", "old"}}
			requests := []string{}
			var lock sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/mount/listmounts" {
					fs := ""
					if mode == "owned" {
						fs = "failed:"
					}
					if mode == "other-owner" {
						fs = "unrelated:"
					}
					if fs != "" {
						json.NewEncoder(w).Encode(map[string]any{"mountPoints": []any{map[string]any{"MountPoint": drive, "Fs": fs}}})
					} else {
						w.Write([]byte(`{"mountPoints":[]}`))
					}
					return
				}
				if r.URL.Path != "/mount/mount" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				var body struct {
					FS string `json:"fs"`
				}
				json.NewDecoder(r.Body).Decode(&body)
				lock.Lock()
				requests = append(requests, body.FS)
				lock.Unlock()
				if mode == "cancel" {
					s.CancelOperation()
				}
				w.Write([]byte(`{}`))
			}))
			defer server.Close()
			s.addr = server.URL
			s.client = server.Client()
			report, e := s.RetryFailedStartupMounts()
			if e != nil {
				t.Fatal(e)
			}
			if len(report.Items) != 4 {
				t.Fatal(report)
			}
			if mode == "normal" {
				if len(requests) != 2 || requests[0] != "failed:" || requests[1] != "cancelled:" || report.Items[2].State != "skipped" || report.Items[3].State != "skipped" {
					t.Fatal(report, requests)
				}
			}
			if mode == "cancel" {
				if len(requests) != 1 || !report.Cancelled || report.Items[0].State != "success" || report.Items[1].State != "cancelled" || !s.desired["failed"] {
					t.Fatal(report, requests)
				}
			}
			if mode == "owned" {
				if len(requests) != 0 || report.Items[0].State != "success" || report.Items[1].State != "failed" {
					t.Fatal(report, requests)
				}
			}
			if mode == "other-owner" {
				if len(requests) != 0 || report.Items[0].State != "failed" {
					t.Fatal(report, requests)
				}
			}
			if s.StartupMountTasks().Active || s.opCancel != nil {
				t.Fatal("retry state/operation not released")
			}
			_, finish, e := s.beginOperation("other")
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.RetryFailedStartupMounts(); e == nil {
				t.Fatal("overlapping retry accepted")
			}
			finish()
		})
	}
}

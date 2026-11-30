package desktop

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestStartupSnapshotAndExitDuringSlowMount(t *testing.T) {
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/mount/mount" {
			close(entered)
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{}"))
	}))
	defer server.Close()
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("没有空闲盘符")
	}
	done := make(chan struct{})
	close(done)
	s := &DesktopService{addr: server.URL, client: &http.Client{Timeout: time.Minute}, done: done, profiles: []Profile{{ID: "slow", Password: "private", Drive: drive, AutoMount: true}}}
	s.startAutoMount()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("未开始测试挂载")
	}
	snapshot := make(chan map[string]any, 1)
	go func() { v, _ := s.Snapshot(); snapshot <- v }()
	select {
	case v := <-snapshot:
		if v["autoRunning"] != true || v["profiles"].([]Profile)[0].Password != "" {
			t.Fatal(v)
		}
	case <-time.After(time.Second):
		t.Fatal("启动状态被慢网络阻塞")
	}
	s.CancelStartupMount() // A user stop must not prevent exit from aborting the slow request.
	closed := make(chan struct{})
	go func() { s.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("退出未取消等待中的挂载请求")
	}
}

func TestAutoMountOptInAndFailureIsolation(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("rclone unavailable")
	}
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "自动挂载.txt"), []byte("auto read"), 0600); err != nil {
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
	for i := 0; i < 50; i++ {
		c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("没有空闲盘符")
	}
	state := t.TempDir()
	s, err := newDesktop(state, engine)
	if err != nil {
		t.Fatal(err)
	}
	auto, err := s.Save(Profile{Name: "自动", URL: "http://" + addr, Drive: drive, AutoMount: true})
	if err != nil {
		s.close()
		t.Fatal(err)
	}
	disabled, err := s.Save(Profile{Name: "手动", URL: "http://" + addr, Drive: drive})
	if err != nil {
		s.close()
		t.Fatal(err)
	}
	conflict, err := s.Save(Profile{Name: "冲突", URL: "http://" + addr, Drive: drive, AutoMount: true})
	if err != nil {
		s.close()
		t.Fatal(err)
	}
	s.close()
	s, err = newDesktop(state, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	s.startAutoMount()
	initial, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range initial["profiles"].([]Profile) {
		if p.Password != "" {
			t.Fatal("启动快照泄漏凭据")
		}
	}
	select {
	case <-s.startupDone:
	case <-time.After(20 * time.Second):
		t.Fatal("自动挂载未完成")
	}
	states, active, _, _ := s.startupSnapshot()
	if active || states[auto.ID].State != "mounted" || states[conflict.ID].State != "failed" || states[disabled.ID].State != "" {
		t.Fatal(states)
	}
	data, err := os.ReadFile(drive + `\自动挂载.txt`)
	if err != nil || string(data) != "auto read" {
		t.Fatal("未真实自动挂载", err)
	}
	if err = s.Unmount(auto.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(drive + `\`); err == nil {
		t.Fatal("手动卸载被自动重挂")
	}
}

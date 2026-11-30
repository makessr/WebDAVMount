package desktop

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func slowBrowseService(t *testing.T) (*DesktopService, <-chan struct{}, func()) {
	t.Helper()
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/operations/list" {
			close(entered)
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{}"))
	}))
	done := make(chan struct{})
	close(done)
	ctx, cancel := context.WithCancel(context.Background())
	s := &DesktopService{dir: t.TempDir(), addr: server.URL, client: &http.Client{Timeout: time.Minute}, done: done, lifeCtx: ctx, lifeCancel: cancel, profiles: []Profile{{ID: "fixture", Name: "private-name", URL: "https://private.example/secret", Password: "private-password"}}}
	return s, entered, func() { cancel(); server.Close() }
}

func TestCancelSlowBrowseAndExportSafeDiagnostics(t *testing.T) {
	s, entered, cleanup := slowBrowseService(t)
	defer cleanup()
	result := make(chan error, 1)
	go func() { _, e := s.Browse("fixture", "private-folder"); result <- e }()
	<-entered
	s.CancelOperation()
	select {
	case e := <-result:
		if e == nil {
			t.Fatal("未取消读取")
		}
	case <-time.After(time.Second):
		t.Fatal("取消被读取锁阻塞")
	}
	s.recordDiagnostic("operations/list", errors.New("private-password https://private.example/secret private-folder"), time.Second)
	s.recordDiagnostic("private-operation", nil, time.Second)
	path, e := s.ExportDiagnostics()
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	text := string(data)
	for _, secret := range []string{"private-password", "private.example", "private-folder", "private-name", "private-operation"} {
		if strings.Contains(text, secret) {
			t.Fatal("导出包含敏感原文")
		}
	}
	if !strings.Contains(text, "cancelled") || !strings.Contains(text, "durationMs") {
		t.Fatal("缺少取消或耗时诊断")
	}
}

func TestExitCancelsSlowBrowse(t *testing.T) {
	s, entered, cleanup := slowBrowseService(t)
	defer cleanup()
	ended := make(chan struct{})
	go func() { s.Browse("fixture", ""); close(ended) }()
	<-entered
	stopped := make(chan struct{})
	go func() { s.shutdown(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("退出被请求阻塞")
	}
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("请求未停止")
	}
}

func TestCacheScanCancellation(t *testing.T) {
	s := &DesktopService{cacheRoot: t.TempDir()}
	for i := 0; i < 1500; i++ {
		f, e := os.CreateTemp(s.cacheRoot, "fixture-")
		if e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
	result := make(chan error, 1)
	go func() { _, e := s.CacheInfo(); result <- e }()
	running := false
	for i := 0; i < 100; i++ {
		s.opMu.Lock()
		running = s.opCancel != nil
		s.opMu.Unlock()
		if running {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !running {
		t.Fatal("扫描未开始")
	}
	s.CancelOperation()
	select {
	case e := <-result:
		if e == nil || !strings.Contains(e.Error(), "取消") {
			t.Fatal("扫描未取消", e)
		}
	case <-time.After(time.Second):
		t.Fatal("缓存扫描未及时结束")
	}
	if _, e := os.Stat(filepath.Join(s.cacheRoot)); e != nil {
		t.Fatal("取消扫描不应删除缓存")
	}
}

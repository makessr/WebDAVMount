package desktop

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRemoteRestartAndEngineRecovery(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, e := os.Stat(engine); e != nil {
		t.Skip("需要rclone")
	}
	source := t.TempDir()
	os.WriteFile(filepath.Join(source, "恢复后读取.txt"), []byte("recovered"), 0600)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := ln.Addr().String()
	ln.Close()
	var server *exec.Cmd
	start := func() {
		server = exec.Command(engine, "serve", "webdav", source, "--addr", addr)
		if e := server.Start(); e != nil {
			t.Fatal(e)
		}
		for i := 0; i < 50; i++ {
			c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
			if e == nil {
				c.Close()
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("服务未启动")
	}
	start()
	defer func() {
		if server != nil {
			server.Process.Kill()
			server.Wait()
		}
	}()
	s, e := newDesktop(t.TempDir(), engine)
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("缺少空闲盘符")
	}
	p, e := s.Save(Profile{Name: "恢复测试", URL: "http://" + addr, Drive: drive})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Mount(p.ID); e != nil {
		t.Fatal(e)
	}
	server.Process.Kill()
	server.Wait()
	server = nil
	if _, e = s.Browse(p.ID, ""); e == nil {
		t.Fatal("服务停止未报错")
	}
	if !strings.Contains(s.health[p.ID], "失败") {
		t.Fatal(s.health)
	}
	start()
	if _, e = s.Browse(p.ID, ""); e != nil {
		t.Fatal("网络恢复后目录失败", e)
	}
	if data, e := os.ReadFile(drive + `\恢复后读取.txt`); e != nil || string(data) != "recovered" {
		t.Fatal("恢复后未缓存文件读取失败", e)
	}
	s.cmd.Process.Kill()
	<-s.done
	snapshot, e := s.Snapshot()
	if e != nil || snapshot["engineOnline"] != false {
		t.Fatal("未显示引擎退出", e)
	}
	for i := 0; i < 50; i++ {
		if _, e = os.Stat(drive + `\`); os.IsNotExist(e) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	result, e := s.Recover()
	if e != nil || result[p.ID] != "已恢复挂载" {
		t.Fatal(result, e)
	}
	if data, e := os.ReadFile(drive + `\恢复后读取.txt`); e != nil || string(data) != "recovered" {
		t.Fatal(e)
	}
	if e = s.Unmount(p.ID); e != nil {
		t.Fatal(e)
	}
	s.cmd.Process.Kill()
	<-s.done
	if _, e = s.Recover(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(drive + `\`); e == nil {
		t.Fatal("恢复重新挂载了手动卸载的连接")
	}
}

func TestDiagnosticErrorsDoNotLeakBackendDetails(t *testing.T) {
	for _, item := range []struct{ detail, want string }{{"401 password=private", "密码"}, {"429 secret-token", "频繁"}, {"x509 secret", "证书"}, {"timeout private", "超时"}, {"connection refused private", "无法连接"}} {
		result := diagnosticError(500, item.detail).Error()
		if !strings.Contains(result, item.want) || strings.Contains(result, "private") || strings.Contains(result, "secret") {
			t.Fatal(result)
		}
	}
}

func TestDiagnosticStatusDistinguishesEndpointNumbers(t *testing.T) {
	cases := []struct {
		name, detail, category string
		stopSearch             bool
	}{
		{"connection refused", "dial tcp 127.0.0.1:54013: connect: connection refused private-marker", "network_unavailable", false},
		{"Windows connection refused", "dial tcp 127.0.0.1:54013: connectex: No connection could be made because the target machine actively refused it. private-marker", "network_unavailable", false},
		{"timeout", `Get "https://fixture.invalid/archive-4291": context deadline exceeded private-marker`, "timeout", false},
		{"TLS", `Get "https://fixture.invalid:54013/": x509: certificate signed by unknown authority private-marker`, "tls_certificate", false},
		{"unavailable with numbered response", "HTTP error 503 (503 Service Unavailable) returned body: account 4012 private-marker", "operation_failed", false},
		{"WebDAV forbidden", "lookup failed: folder 4012 private-marker: 403 Forbidden", "authentication_or_permission", false},
		{"Google authentication", "failed to read: googleapi: Error 401: private-marker", "authentication_or_permission", true},
		{"S3 throttling", "operation error S3: ListObjectsV2, https response error StatusCode: 429, RequestID: private-marker", "rate_limited", false},
		{"Yandex authentication", "[401 - UnauthorizedError] private-marker", "authentication_or_permission", true},
		{"Azure forbidden", "RESPONSE 403: private-marker", "authentication_or_permission", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := diagnosticError(500, c.detail)
			if got := diagnosticCategory(err); got != c.category || strings.Contains(err.Error(), "private-marker") {
				t.Fatalf("category %q, want %q; diagnostic: %v", got, c.category, err)
			}
			var access remoteAccessError
			if stop := errors.As(err, &access) && access.stopSearch; stop != c.stopSearch {
				t.Fatalf("stop search = %t, want %t", stop, c.stopSearch)
			}
			s := &DesktopService{maintenance: &connectionMaintenance{settings: MaintenanceSettings{RemoteChecks: true}}}
			s.maintenanceAccess("fixture", err)
			probe := s.MaintenanceInfo().Connections["fixture"]
			paused := c.category == "authentication_or_permission" || c.category == "tls_certificate"
			if paused && (probe.State != "paused" || probe.NextRetry != "") ||
				!paused && (probe.State != "offline" || probe.NextRetry == "") {
				t.Fatalf("unexpected background retry state: %+v", probe)
			}
		})
	}
}

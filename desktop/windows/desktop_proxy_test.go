package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProxySettingsStoredWithoutReturningPassword(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	s.loadEngineProxy()
	if s.proxy.settings.Mode != "environment" {
		t.Fatal("existing installations must retain inherited behavior")
	}
	config := ProxySettings{
		Mode: "manual", Protocol: "socks5", Host: "::1", Port: 7897,
		Username: "proxy-test", Password: "fixture-secret", Bypass: "nas.local; 192.168.0.0/16",
	}
	info, err := s.SaveProxySettings(config)
	if err != nil || !info.Pending || !info.HasPassword || info.Settings.Password != "" {
		t.Fatal("settings should be saved for restart without returning the password", err)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "proxy-settings.enc"))
	if err != nil || bytes.Contains(data, []byte(config.Password)) || json.Valid(data) {
		t.Fatal("proxy settings must be encrypted", err)
	}
	s.loadEngineProxy()
	want := "socks5://proxy-test:fixture-secret@[::1]:7897"
	if s.proxy.https != want || s.proxy.bypass != "nas.local,192.168.0.0/16" || s.ProxyInfo().Pending {
		t.Fatal("saved proxy was not applied on restart")
	}
	edit := info.Settings
	edit.Bypass = ""
	if _, err := s.SaveProxySettings(edit); err != nil {
		t.Fatal("unchanged endpoint should be able to preserve its stored password")
	}
	edit.Port++
	if _, err := s.SaveProxySettings(edit); err == nil {
		t.Fatal("a different endpoint must not inherit the password")
	}
}

func TestSystemProxyAndDirectEnvironment(t *testing.T) {
	config := ProxySettings{Mode: "system"}
	route, err := resolveEngineProxy(config, func() (string, string, error) {
		return "http=127.0.0.1:8080;https=socks5://127.0.0.1:7897", "*.internal;192.168.0.0/16", nil
	})
	if err != nil || route.http != "http://127.0.0.1:8080" || route.https != "socks5://127.0.0.1:7897" || route.bypass != "*.internal,192.168.0.0/16" {
		t.Fatal("Windows protocol and bypass settings were not read correctly", err)
	}
	if _, err := resolveEngineProxy(config, func() (string, string, error) {
		return "127.0.0.1:8080", "<local>", nil
	}); err == nil {
		t.Fatal("an unsupported system bypass rule must not be silently ignored")
	}
	route = engineProxy{settings: ProxySettings{Mode: "direct"}}
	env := strings.Join(route.environment([]string{"http_proxy=old", "HTTPS_PROXY=old", "NO_PROXY=*", "ALL_PROXY=old", "RCLONE_CONFIG=old", "PATH=keep"}), ";")
	if env != "PATH=keep;HTTP_PROXY=;HTTPS_PROXY=;NO_PROXY=" {
		t.Fatal("direct mode retained inherited proxy or rclone overrides")
	}
}

func TestMEGAEngineUsesHTTPProxy(t *testing.T) {
	target := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case target <- r.Method + " " + r.Host:
		default:
		}
		http.Error(w, "Proxy Authentication Required", http.StatusProxyAuthRequired)
	}))
	defer server.Close()
	host, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	s := startProxyTestEngine(t, "http", host, port)
	err = readProxyTestMEGA(s)
	select {
	case value := <-target:
		if !strings.HasPrefix(value, "CONNECT ") || !strings.Contains(value, "mega") {
			t.Fatal("unexpected proxy request", value)
		}
	default:
		t.Fatal("MEGA did not contact the local HTTP proxy", err)
	}
	if err == nil || !strings.Contains(err.Error(), "网盘登录失败") {
		t.Fatal("MEGA login failure should show a safe diagnostic", err)
	}
	if _, err := s.proxy.probeMEGA(context.Background()); err != errProxyAuthentication {
		t.Fatal("network test should distinguish proxy authentication from a MEGA login failure", err)
	}
}

func TestMEGAEngineUsesSOCKS5Proxy(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	target := make(chan string, 1)
	go func() {
		defer listener.Close()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		var hello [2]byte
		if _, err := io.ReadFull(conn, hello[:]); err != nil || hello[0] != 5 {
			return
		}
		if _, err := io.CopyN(io.Discard, conn, int64(hello[1])); err != nil {
			return
		}
		_, _ = conn.Write([]byte{5, 0})
		var header [5]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil || header[0] != 5 || header[1] != 1 || header[3] != 3 {
			return
		}
		address := make([]byte, int(header[4])+2)
		if _, err := io.ReadFull(conn, address); err != nil {
			return
		}
		name := string(address[:len(address)-2])
		target <- net.JoinHostPort(name, strconv.Itoa(int(binary.BigEndian.Uint16(address[len(address)-2:]))))
		_, _ = conn.Write([]byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0})
	}()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	s := startProxyTestEngine(t, "socks5", host, port)
	err = readProxyTestMEGA(s)
	select {
	case addr := <-target:
		if !strings.Contains(addr, "mega") || !strings.HasSuffix(addr, ":443") {
			t.Fatal("SOCKS5 should receive the MEGA hostname and HTTPS port", addr)
		}
	default:
		t.Fatal("MEGA did not contact the local SOCKS5 proxy", err)
	}
	if err == nil || !strings.Contains(err.Error(), "网盘登录失败") {
		t.Fatal("MEGA login failure should show a safe diagnostic", err)
	}
}

func startProxyTestEngine(t *testing.T, protocol, host, port string) *DesktopService {
	t.Helper()
	t.Setenv("X_MEGA_API_URL", "")
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(engine); os.IsNotExist(err) {
		t.Skip("needs rclone")
	}
	settings := &DesktopService{dir: t.TempDir()}
	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	_, err = settings.SaveProxySettings(ProxySettings{Mode: "manual", Protocol: protocol, Host: host, Port: number})
	if err != nil {
		t.Fatal(err)
	}
	s, err := newDesktop(settings.dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s
}

func readProxyTestMEGA(s *DesktopService) error {
	profile := Profile{ID: "davmegaproxy", Provider: "mega", User: "fixture@example.test", Password: "fixture-only"}
	if err := s.configure(profile); err != nil {
		return err
	}
	_, err := s.call("operations/list", map[string]string{"fs": profile.remoteFS(), "remote": ""})
	return err
}

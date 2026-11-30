package desktop

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestRemoteSearchRealDAVScopeReadOnlyAndLocation(t *testing.T) {
	s := migrationTestDesktop(t)
	source := t.TempDir()
	for _, file := range []string{"文件区/2026报告.TXT", "文件区/nested/季度报告.pdf", "外部报告.txt"} {
		p := filepath.Join(source, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("synthetic content must not be downloaded or changed"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(source, "文件区", "报告归档"), 0700); err != nil {
		t.Fatal(err)
	}
	before := migrationInterruptionHashes(t, source)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	server := exec.Command(s.cmd.Path, "serve", "webdav", source, "--addr", addr)
	server.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	ready := false
	for i := 0; i < 50; i++ {
		conn, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			conn.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("DAV not ready")
	}
	upstream, _ := url.Parse("http://" + addr)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	var methodsMu sync.Mutex
	methods := map[string]int{}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methodsMu.Lock()
		methods[r.Method]++
		methodsMu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		if _, e := os.Stat(string(c) + `:\`); os.IsNotExist(e) {
			drive = string(c) + ":"
			break
		}
	}
	if drive == "" {
		t.Fatal("no free test drive letter")
	}
	profile, err := s.Save(Profile{Name: "隔离搜索测试", URL: front.URL, Drive: drive})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: profile.ID, Base: "文件区", Query: "报告", Kind: "all", Recursive: true})
	if err != nil || result.Phase != "done" || result.Matched != 3 || result.Directories != 3 {
		t.Fatal(result, err)
	}
	found := false
	for _, item := range result.Items {
		if !strings.HasPrefix(item.Path, "文件区/") {
			t.Fatal("searched outside requested base", item)
		}
		if item.Path == "文件区/nested/季度报告.pdf" {
			found = true
			listing, e := s.Browse(profile.ID, "文件区/nested")
			if e != nil || len(listing["list"].([]any)) != 1 {
				t.Fatal("result cannot be located", listing, e)
			}
		}
	}
	if !found {
		t.Fatal("nested match missing")
	}
	methodsMu.Lock()
	observed := map[string]int{}
	for method, count := range methods {
		observed[method] = count
	}
	methodsMu.Unlock()
	for _, method := range []string{"GET", "PUT", "POST", "DELETE", "MOVE", "COPY", "MKCOL", "PATCH"} {
		if observed[method] != 0 {
			t.Fatal("content transfer or mutation occurred", observed)
		}
	}
	if observed["PROPFIND"] == 0 || !reflect.DeepEqual(before, migrationInterruptionHashes(t, source)) {
		t.Fatal("source changed or metadata reads absent")
	}
	report := map[string]any{"status": "PASS", "scope": "isolated local folders, real rclone WebDAV source and client, no user account or mount", "matches": 3, "directories": 3, "nestedLocationReadable": true, "sourceHashesUnchanged": true, "providerMethods": observed, "fileContentGETs": 0}
	data, _ := json.MarshalIndent(report, "", "  ")
	out := filepath.Join("testdata", "remote-search-real-"+time.Now().UTC().Format("20060102T150405.000000000")+".json")
	if err = os.WriteFile(out, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("report:", out)
}

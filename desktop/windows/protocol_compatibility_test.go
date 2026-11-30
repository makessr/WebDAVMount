package desktop

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGenericDiagnosticIsNotAuthenticationFailure(t *testing.T) {
	err := errors.New("操作失败（HTTP 500），请检查地址、网盘权限和网络后重试")
	if got := diagnosticCategory(err); got != "operation_failed" {
		t.Fatalf("generic error category = %s", got)
	}
}

// A deliberately small, independent HTTP/DAV fixture, not a full WebDAV server.
// It exercises actual rclone parsing/authentication instead of mocking its RC API.
func TestDAVProtocolAuthenticationEncodingAndRange(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("requires bundled rclone")
	}
	const folder = "资料 # % & +"
	const filename = "读我 # % & +.txt"
	const bodyMarker = "private-response-marker"
	payload := make([]byte, 8<<20)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	var status atomic.Int32
	var authenticated, ranges atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "fixture-user" || password != "fixture-password" {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			http.Error(w, bodyMarker, http.StatusUnauthorized)
			return
		}
		authenticated.Add(1)
		if code := int(status.Load()); code != 0 {
			http.Error(w, bodyMarker+" reference-id=4012", code)
			return
		}
		if r.Method == "OPTIONS" {
			w.Header().Set("DAV", "1, 2")
			w.Header().Set("Allow", "OPTIONS, PROPFIND, GET, HEAD")
			return
		}
		if r.Method == "PROPFIND" {
			// Prefix and percent-encoded hrefs are intentionally unlike rclone serve output.
			type entry struct {
				path string
				dir  bool
				size int
			}
			var entries []entry
			switch strings.TrimSuffix(r.URL.Path, "/") {
			case "/dav":
				entries = []entry{{"/dav/", true, 0}}
				if r.Header.Get("Depth") != "0" {
					entries = append(entries, entry{"/dav/" + folder + "/", true, 0}, entry{"/dav/片段.bin", false, len(payload)})
				}
			case "/dav/" + folder:
				entries = []entry{{"/dav/" + folder + "/", true, 0}}
				if r.Header.Get("Depth") != "0" {
					entries = append(entries, entry{"/dav/" + folder + "/" + filename, false, 7})
				}
			default:
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
			for _, e := range entries {
				href := (&url.URL{Path: e.path}).EscapedPath()
				kind := ""
				if e.dir {
					kind = "<d:collection/>"
				}
				fmt.Fprintf(w, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype>%s</d:resourcetype><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>Sun, 15 Nov 2026 00:00:00 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, strings.ReplaceAll(href, "&", "&amp;"), kind, e.size)
			}
			io.WriteString(w, `</d:multistatus>`)
			return
		}
		if r.Method == "GET" || r.Method == "HEAD" {
			var data []byte
			switch r.URL.Path {
			case "/dav/片段.bin":
				data = payload
			case "/dav/" + folder + "/" + filename:
				data = []byte("encoded")
			default:
				http.NotFound(w, r)
				return
			}
			if r.Method == "GET" && r.Header.Get("Range") != "" {
				ranges.Add(1)
			}
			http.ServeContent(w, r, "fixture", time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), bytes.NewReader(data))
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, err := os.Stat(d + `\`); os.IsNotExist(err) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("需要空闲盘符")
	}
	p, err := s.Save(Profile{Name: "协议兼容验收", URL: server.URL + "/dav/", User: "fixture-user", Password: "wrong-fixture-password", Drive: drive})
	if err != nil {
		t.Fatal(err)
	}
	assertFailure := func(want string) {
		t.Helper()
		_, err := s.Browse(p.ID, "")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("错误分类期望%q，实际%v", want, err)
		}
		for _, sensitive := range []string{bodyMarker, server.URL, "fixture-user", "fixture-password"} {
			if strings.Contains(err.Error(), sensitive) {
				t.Fatal("错误包含协议原文或凭据")
			}
		}
	}
	assertFailure("密码")
	p.Password = "fixture-password"
	p, err = s.Save(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		code int32
		want string
	}{{403, "权限"}, {429, "频繁"}, {503, "操作失败"}} {
		status.Store(item.code)
		assertFailure(item.want)
	}
	status.Store(0)
	listing, err := s.Browse(p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	items := listing["list"].([]any)
	if len(items) != 2 {
		t.Fatalf("根目录条目%d", len(items))
	}
	found := false
	for _, item := range items {
		m := item.(map[string]any)
		if m["Name"] == folder && m["IsDir"] == true {
			found = true
		}
	}
	if !found {
		t.Fatal("中文特殊字符目录未正确解码")
	}
	listing, err = s.Browse(p.ID, folder)
	if err != nil {
		t.Fatal(err)
	}
	items = listing["list"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["Name"] != filename {
		t.Fatal("嵌套文件名未正确解码")
	}
	if err = s.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(drive+`\`, folder, filename))
	if err != nil || string(data) != "encoded" {
		t.Fatalf("特殊路径实挂载读取失败: %v", err)
	}
	f, err := os.Open(drive + `\片段.bin`)
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int64{2 << 20, 0, (8 << 20) - 4096} {
		data := make([]byte, 4096)
		n, err := f.ReadAt(data, offset)
		if err != nil || n != len(data) || !bytes.Equal(data, payload[offset:offset+4096]) {
			f.Close()
			t.Fatalf("Range读取错误: offset=%d n=%d err=%v", offset, n, err)
		}
	}
	f.Close()
	if ranges.Load() == 0 || authenticated.Load() == 0 {
		t.Fatal("未观察到认证或Range请求")
	}
	if err = s.Unmount(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(drive + `\`); !os.IsNotExist(err) {
		t.Fatal("盘符未清理")
	}
	export, err := s.ExportDiagnostics()
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile(export)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{bodyMarker, server.URL, "fixture-user", "fixture-password", folder, filename} {
		if bytes.Contains(report, []byte(marker)) {
			t.Fatal("诊断导出包含敏感输入")
		}
	}
	for _, category := range []string{"authentication_or_permission", "rate_limited", "operation_failed", "success"} {
		if !bytes.Contains(report, []byte(category)) {
			t.Fatalf("诊断导出缺少分类%s", category)
		}
	}
	t.Log("PASS: auth rejection/update, 403/429/503 classification, encoded DAV hrefs, mounted Range reads and diagnostic redaction")
}

func TestDAVRejectsUntrustedCertificate(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("requires bundled rclone")
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	p, err := s.Save(Profile{Name: "证书验收", URL: server.URL, Drive: "Z:"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Browse(p.ID, "")
	if err == nil || !strings.Contains(err.Error(), "证书") {
		t.Fatalf("未拒绝不受信任证书: %v", err)
	}
	if strings.Contains(err.Error(), server.URL) {
		t.Fatal("证书错误泄露地址")
	}
	export, err := s.ExportDiagnostics()
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile(export)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(report, []byte("tls_certificate")) || bytes.Contains(report, []byte(server.URL)) {
		t.Fatal("证书诊断分类或脱敏不正确")
	}
	t.Log("PASS: untrusted HTTPS certificate rejected with sanitized error; trust settings unchanged")
}

package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Metadata-only DAV fixture for native UI acceptance. Never mounts or uses accounts.
func TestServeLargeDirectoryUI(t *testing.T) {
	root := os.Getenv("WEBDAVMOUNT_METADATA_UI_ROOT")
	if root == "" {
		t.Skip("metadata UI server not requested")
	}
	base, _ := filepath.Abs("testdata")
	root, _ = filepath.Abs(root)
	if !strings.HasPrefix(root, base+string(os.PathSeparator)) || !strings.HasPrefix(filepath.Base(root), "metadata-ui-") {
		t.Fatal("dedicated fixture required")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	item := func(path string, dir bool, size int) string {
		collection := ""
		if dir {
			collection = "<d:collection/>"
		}
		return fmt.Sprintf(`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype>%s</d:resourcetype><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>Mon, 16 Nov 2026 00:00:00 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, path, collection, size)
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
	b.WriteString(item("/", true, 0))
	b.WriteString(item("/"+url.PathEscape("中文目录")+"/", true, 0))
	for i := 0; i < 100000; i++ {
		b.WriteString(item("/"+url.PathEscape(fmt.Sprintf("文件-%06d.txt", i)), false, i))
	}
	b.WriteString(`</d:multistatus>`)
	listing := b.String()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "OPTIONS" {
			w.Header().Set("DAV", "1, 2")
			w.WriteHeader(200)
			return
		}
		if r.Method != "PROPFIND" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(207)
		if r.URL.Path == "/" {
			fmt.Fprint(w, listing)
			return
		}
		fmt.Fprint(w, `<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`+item("/"+url.PathEscape("中文目录")+"/", true, 0)+item("/"+url.PathEscape("中文目录")+"/"+url.PathEscape("返回验证.txt"), false, 12)+`</d:multistatus>`)
	}))
	defer server.Close()
	engine, _ := filepath.Abs("bin/rclone.exe")
	s, err := newDesktop(filepath.Join(root, "state"), engine)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Save(Profile{Name: "十万项目录界面验证", URL: server.URL, Drive: "Z:"}); err != nil {
		s.close()
		t.Fatal(err)
	}
	s.close()
	data, _ := json.Marshal(map[string]any{"root": root, "state": filepath.Join(root, "state"), "serverURL": server.URL, "serverTestPID": os.Getpid(), "fixture": "generated DAV metadata only; no file bodies"})
	if err := os.WriteFile(filepath.Join(root, "ready.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(20 * time.Minute)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline:
			t.Fatal("UI fixture deadline reached")
		case <-tick.C:
			if _, err := os.Stat(filepath.Join(root, "stop")); err == nil {
				return
			}
		}
	}
}

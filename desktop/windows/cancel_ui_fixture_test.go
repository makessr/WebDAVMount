package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Explicit local UI fixture: control="slow" delays only directory listings.
func TestServeCancellationUI(t *testing.T) {
	root := os.Getenv("WEBDAVMOUNT_CANCEL_UI_ROOT")
	if root == "" {
		t.Skip("cancellation UI fixture not requested")
	}
	base, _ := filepath.Abs("testdata")
	root, _ = filepath.Abs(root)
	if !strings.HasPrefix(root, base+string(os.PathSeparator)) || !strings.HasPrefix(filepath.Base(root), "cancel-ui-") {
		t.Fatal("dedicated testdata directory required")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	control := filepath.Join(root, "control")
	if err := os.WriteFile(control, []byte("fast"), 0600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Write([]byte("fixture-read"))
			return
		}
		if r.Method == "HEAD" {
			w.Header().Set("Content-Length", "12")
			return
		}
		if r.Method == "OPTIONS" {
			w.Header().Set("DAV", "1, 2")
			return
		}
		if r.Method != "PROPFIND" {
			w.WriteHeader(405)
			return
		}
		listing := r.Header.Get("Depth") != "0"
		mode, _ := os.ReadFile(control)
		if listing && string(mode) == "slow" {
			select {
			case <-r.Context().Done():
				return
			case <-stop:
				return
			case <-time.After(8 * time.Second):
			}
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(207)
		body := `<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype><d:getlastmodified>Mon, 16 Nov 2026 00:00:00 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
		if listing {
			body += `<d:response><d:href>/fixture.txt</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>12</d:getcontentlength><d:getlastmodified>Mon, 16 Nov 2026 00:00:00 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
		}
		w.Write([]byte(body + `</d:multistatus>`))
	}))
	defer server.Close()
	engine, _ := filepath.Abs("bin/rclone.exe")
	s, err := newDesktop(filepath.Join(root, "state"), engine)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Save(Profile{Name: "取消读取状态验证", URL: server.URL, Drive: "Z:"}); err != nil {
		s.close()
		t.Fatal(err)
	}
	s.close()
	data, _ := json.Marshal(map[string]any{"root": root, "state": filepath.Join(root, "state"), "serverURL": server.URL, "serverTestPID": os.Getpid()})
	if err := os.WriteFile(filepath.Join(root, "ready.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(20 * time.Minute)
	for {
		select {
		case <-deadline:
			t.Fatal("fixture deadline")
		case <-tick.C:
			if _, err := os.Stat(filepath.Join(root, "stop")); err == nil {
				return
			}
		}
	}
}

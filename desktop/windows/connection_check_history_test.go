package desktop

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConnectionCheckHistoryPersistsBoundedPrivateResults(t *testing.T) {
	s := favoriteTestService(t)
	key := connectionCheckHistoryKey(s.profiles[0])
	for i := 0; i < connectionCheckHistoryLimit+2; i++ {
		state := "failed"
		if i%2 != 0 {
			state = "success"
		}
		rows := []connectionCheckHistoryRow{{Key: key, State: state, Mount: "未挂载"}}
		if err := s.recordConnectionCheckLocked(rows); err != nil {
			t.Fatal(err)
		}
	}
	reopened := &DesktopService{dir: s.dir, profiles: []Profile{{ID: "renamed", PresetKey: "one", Name: "测试连接已改名"}}}
	history := reopened.ConnectionCheckHistory()
	if history.Warning != "" || len(history.Entries) != connectionCheckHistoryLimit {
		t.Fatal(history)
	}
	latest := history.Entries[0].Items[0]
	if latest.Name != "测试连接已改名" || latest.State != "success" || latest.Previous != "failed" {
		t.Fatal(latest)
	}
	if prior := history.Entries[connectionCheckHistoryLimit-1].Items[0].Previous; prior != "" {
		t.Fatal("comparison survived beyond retention", prior)
	}
	path := filepath.Join(s.dir, connectionCheckHistoryFile)
	ciphertext, err := os.ReadFile(path)
	if err != nil || bytes.Contains(ciphertext, []byte(key)) {
		t.Fatal("history was not encrypted", err)
	}
	plain, err := crypt(ciphertext, true)
	if err != nil || strings.Contains(string(plain), s.profiles[0].URL) ||
		strings.Contains(string(plain), s.profiles[0].Password) || strings.Contains(string(plain), "测试连接已改名") {
		t.Fatal("unexpected identifying data persisted", err)
	}
	damaged := []byte("invalid encrypted history")
	if err = os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.recordConnectionCheckLocked([]connectionCheckHistoryRow{{Key: key, State: "success", Mount: "未挂载"}}); err == nil {
		t.Fatal("damaged history overwritten without explicit confirmation")
	}
	preserved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(preserved, damaged) {
		t.Fatal("damaged history was not preserved", err)
	}
	if err = s.ClearConnectionCheckHistory(); err != nil {
		t.Fatal(err)
	}
	if history = reopened.ConnectionCheckHistory(); history.Warning != "" || len(history.Entries) != 0 {
		t.Fatal(history)
	}
}

func TestConnectionCheckHistoryIgnoresSkippedRowsWhenComparing(t *testing.T) {
	s := favoriteTestService(t)
	first, second := connectionCheckHistoryKey(s.profiles[0]), connectionCheckHistoryKey(s.profiles[1])
	for _, rows := range [][]connectionCheckHistoryRow{
		{{Key: first, State: "failed", Mount: "未挂载"}},
		{{Key: first, State: "skipped", Mount: "未挂载"}, {Key: second, State: "success", Mount: "已挂载"}},
		{{Key: first, State: "success", Mount: "未挂载"}},
	} {
		if err := s.recordConnectionCheckLocked(rows); err != nil {
			t.Fatal(err)
		}
	}
	report := s.ConnectionCheckHistory()
	if report.Warning != "" || len(report.Entries) != 3 ||
		report.Entries[0].Items[0].Previous != "failed" || report.Entries[1].Items[0].Previous != "" {
		t.Fatal(report)
	}
}

func TestConnectionCheckHistoryRealEngineReconnect(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated engine acceptance")
	}
	s := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) == 0 {
		t.Fatal("an unused drive letter is required", err)
	}
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "连接记录.txt"), []byte("read only"), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint := startConnectionAcceptanceDAV(t, s.cmd.Path, source)
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var reject atomic.Bool
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reject.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer gateway.Close()
	profile, err := s.Save(Profile{Name: "目录体检", Drive: drives[0], URL: gateway.URL})
	if err != nil {
		t.Fatal(err)
	}
	check := func(service *DesktopService, wanted string) {
		t.Helper()
		items, err := service.CheckConnections([]string{profile.ID})
		if err != nil || len(items) != 1 || items[0].State != wanted {
			t.Fatal(items, err)
		}
	}
	check(s, "success")
	reject.Store(true)
	check(s, "failed")
	dir, engine := s.dir, s.cmd.Path
	s.close()
	reopened, err := newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	reject.Store(false)
	check(reopened, "success")
	report := reopened.ConnectionCheckHistory()
	if report.Warning != "" || len(report.Entries) != 3 ||
		report.Entries[0].Items[0].Previous != "failed" || report.Entries[1].Items[0].Previous != "success" {
		t.Fatal(report)
	}
	if report.Entries[0].Items[0].Name != profile.Name || report.Entries[0].Items[0].Mount != "未挂载" {
		t.Fatal(report)
	}
}

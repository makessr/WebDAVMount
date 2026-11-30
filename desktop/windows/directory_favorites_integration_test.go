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
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestDirectoryFavoritesRealEngineRenameRestartAndReadOnly(t *testing.T) {
	s := migrationTestDesktop(t)
	source := t.TempDir()
	folder := "工作 # % 中文"
	if err := os.Mkdir(filepath.Join(source, folder), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, folder, "只读文件.txt"), []byte("synthetic source stays unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	before := migrationInterruptionHashes(t, source)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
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
	u, _ := url.Parse("http://" + addr)
	proxy := httputil.NewSingleHostReverseProxy(u)
	var gets, writes, requests atomic.Int32
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == "GET" {
			gets.Add(1)
		}
		if r.Method != "PROPFIND" && r.Method != "HEAD" && r.Method != "OPTIONS" && r.Method != "GET" {
			writes.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()
	p, err := s.Save(Profile{Name: "收藏测试", URL: front.URL, Drive: "Z:"})
	if err != nil {
		t.Fatal(err)
	}
	baseline := requests.Load()
	if err = s.MoveConnectionsToGroup([]string{p.ID}, "工作分组"); err != nil {
		t.Fatal(err)
	}
	items, err := s.SaveDirectoryFavorite(p.ID, DirectoryFavorite{Name: "工作资料", Path: folder})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != baseline {
		t.Fatal("adding a favorite contacted remote source")
	}
	oldID := p.ID
	p.Name = "重命名后的网盘"
	p.DirectoryFavorites = []DirectoryFavorite{{ID: "forged", Name: "forged", Path: "wrong"}}
	p.Group = "forged-group"
	p, err = s.Save(p)
	if err != nil || p.ID == oldID || len(p.DirectoryFavorites) != 0 || p.Group != "工作分组" {
		t.Fatal("profile edit/return privacy", p, err)
	}
	current, err := s.DirectoryFavorites(p.ID)
	if err != nil || !reflect.DeepEqual(current, items) {
		t.Fatal("editing profile lost favorites", current, err)
	}
	s.close()
	next, err := newDesktop(s.dir, s.cmd.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()
	if restored, err := next.find(p.ID); err != nil || restored.Group != "工作分组" {
		t.Fatal("editing/restarting lost group", err)
	}
	current, err = next.DirectoryFavorites(p.ID)
	if err != nil || !reflect.DeepEqual(current, items) {
		t.Fatal("restart lost favorites", current, err)
	}
	listing, err := next.Browse(p.ID, current[0].Path)
	if err != nil || len(listing["list"].([]any)) != 1 {
		t.Fatal("favorite path could not be opened", listing, err)
	}
	if _, err = next.RemoveDirectoryFavorite(p.ID, current[0].ID); err != nil {
		t.Fatal(err)
	}
	if gets.Load() != 0 || writes.Load() != 0 || !reflect.DeepEqual(before, migrationInterruptionHashes(t, source)) {
		t.Fatal("favorite navigation read content or changed source")
	}
	report := map[string]any{"status": "PASS", "profileEditPreservedFavorites": true, "newEngineID": true, "restartPreservedFavorites": true, "openedChineseSpaceHashPercentPath": true, "addingFavoriteDidNotContactProvider": true, "contentGETs": gets.Load(), "writes": writes.Load(), "sourceHashesUnchanged": true, "scope": "isolated real rclone and local WebDAV; no user account or mount"}
	data, _ := json.MarshalIndent(report, "", "  ")
	file := filepath.Join("testdata", "favorites-real-"+time.Now().UTC().Format("20060102T150405.000000000")+".json")
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("report:", file)
}

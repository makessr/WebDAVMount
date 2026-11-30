package desktop

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestConnectionGroupsRealMountedIsolation(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_GROUP_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated real-mount acceptance")
	}
	var drives []string
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	for c := 'Z'; c >= 'D' && len(drives) < 3; c-- {
		if mask&(1<<uint(c-'A')) != 0 {
			continue
		}
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drives = append(drives, d)
		}
	}
	if len(drives) != 3 {
		t.Fatal("three unused letters required")
	}
	s := migrationTestDesktop(t)
	source := t.TempDir()
	data := bytes.Repeat([]byte("group read-only content\n"), 4096)
	if e := os.WriteFile(filepath.Join(source, "中文 # %.txt"), data, 0600); e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := ln.Addr().String()
	ln.Close()
	server := exec.Command(s.cmd.Path, "serve", "webdav", source, "--addr", addr)
	server.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if e = server.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	ready := false
	for i := 0; i < 100; i++ {
		c, e := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if e == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("source not ready")
	}
	u, _ := url.Parse("http://" + addr)
	proxy := httputil.NewSingleHostReverseProxy(u)
	var requests, writes atomic.Int32
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Method {
		case "GET", "HEAD", "PROPFIND", "OPTIONS":
		default:
			writes.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()
	var profiles []Profile
	for i, d := range drives {
		p, e := s.Save(Profile{Name: []string{"工作甲", "工作乙", "私人网盘"}[i], URL: front.URL, Drive: d})
		if e != nil {
			t.Fatal(e)
		}
		profiles = append(profiles, p)
	}
	baseline := requests.Load()
	ids := []string{profiles[0].ID, profiles[1].ID}
	if e = s.MoveConnectionsToGroup(ids, "工作"); e != nil {
		t.Fatal(e)
	}
	if e = s.MoveConnectionsToGroup([]string{profiles[2].ID}, "私人"); e != nil {
		t.Fatal(e)
	}
	if requests.Load() != baseline {
		t.Fatal("metadata grouping contacted provider")
	}
	report, e := s.MountGroup("工作")
	if e != nil || len(report.Items) != 2 {
		t.Fatal(report, e)
	}
	for _, item := range report.Items {
		if item.State != "success" {
			t.Fatal(report)
		}
	}
	for _, d := range drives[:2] {
		got, e := os.ReadFile(filepath.Join(d+`\`, "中文 # %.txt"))
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("mount read", e)
		}
	}
	if _, e = os.Stat(drives[2] + `\`); !os.IsNotExist(e) {
		t.Fatal("other group was mounted")
	}
	pid := s.cmd.Process.Pid
	baseline = requests.Load()
	if e = s.MoveConnectionsToGroup([]string{ids[0]}, "临时整理"); e != nil {
		t.Fatal(e)
	}
	if e = s.MoveConnectionsToGroup([]string{ids[0]}, "工作"); e != nil {
		t.Fatal(e)
	}
	if e = s.RenameConnectionGroup("工作", "工作资料"); e != nil {
		t.Fatal(e)
	}
	if e = s.MoveConnectionInGroup(ids[1], -1); e != nil {
		t.Fatal(e)
	}
	if requests.Load() != baseline || pid != s.cmd.Process.Pid {
		t.Fatal("mounted metadata edit changed engine/provider")
	}
	other, e := s.UnmountGroup("私人")
	if e != nil || len(other.Items) != 1 || other.Items[0].State != "skipped" {
		t.Fatal(other, e)
	}
	for _, d := range drives[:2] {
		if _, e = os.Stat(d + `\`); e != nil {
			t.Fatal("other group operation unmounted working disk", e)
		}
	}
	private, e := s.MountGroup("私人")
	if e != nil || len(private.Items) != 1 || private.Items[0].State != "success" {
		t.Fatal(private, e)
	}
	report, e = s.UnmountGroup("工作资料")
	if e != nil || len(report.Items) != 2 {
		t.Fatal(report, e)
	}
	for _, item := range report.Items {
		if item.State != "success" {
			t.Fatal(report)
		}
	}
	privateData, e := os.ReadFile(filepath.Join(drives[2]+`\`, "中文 # %.txt"))
	if e != nil || !bytes.Equal(privateData, data) {
		t.Fatal("unmounting work group interrupted mounted private disk", e)
	}
	private, e = s.UnmountGroup("私人")
	if e != nil || len(private.Items) != 1 || private.Items[0].State != "success" {
		t.Fatal(private, e)
	}
	s.close()
	next, e := newDesktop(s.dir, s.cmd.Path)
	if e != nil {
		t.Fatal(e)
	}
	defer next.close()
	if next.profiles[0].ID != ids[1] || next.profiles[1].ID != ids[0] || next.profiles[0].Group != "工作资料" || next.profiles[2].Group != "私人" {
		t.Fatal("restart lost grouping or order")
	}
	if e = next.RenameConnectionGroup("工作资料", ""); e != nil {
		t.Fatal(e)
	}
	for _, d := range drives {
		if _, e = os.Stat(d + `\`); !os.IsNotExist(e) {
			t.Fatal("owned disk retained", d)
		}
	}
	got, e := os.ReadFile(filepath.Join(source, "中文 # %.txt"))
	if e != nil || !bytes.Equal(got, data) || writes.Load() != 0 {
		t.Fatal("source changed", e)
	}
	result := map[string]any{"status": "PASS", "realWinFsp": true, "selectedGroupMounts": 2, "otherGroupUntouched": true, "mountedMetadataEditsContactProvider": false, "engineRestartedDuringEdit": false, "encryptedRestartOrderPreserved": true, "dissolveRetainedProfiles": len(next.profiles) == 3, "sourceUnchanged": true, "providerWrites": writes.Load(), "ownLettersReleased": true, "realProviderTested": false}
	if file := os.Getenv("WEBDAVMOUNT_GROUP_REPORT"); file != "" {
		data, _ := json.MarshalIndent(result, "", "  ")
		f, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.Write(data)
		ce := f.Close()
		if e != nil || ce != nil {
			t.Fatal(e, ce)
		}
	}
}

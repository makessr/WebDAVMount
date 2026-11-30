package desktop

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Verifies old cache ranges survive the official -> custom engine change.
// The new mount acquires directory metadata online before the service stops;
// this is deliberately not an offline-startup test.
func TestOfficialToCustomEngineCacheContinuity(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_ENGINE_UPGRADE_ACCEPTANCE") != "1" {
		t.Skip("engine upgrade acceptance not requested")
	}
	official, _ := filepath.Abs("tools/rclone-v1.76.0-windows-amd64/rclone.exe")
	custom, _ := filepath.Abs("bin/rclone.exe")
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("unused drive required")
	}
	source := t.TempDir()
	state := t.TempDir()
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i % 251)
	}
	const name = "旧引擎缓存.bin"
	if err := os.WriteFile(filepath.Join(source, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	server := exec.Command(official, "serve", "webdav", source, "--addr", addr)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			server.Process.Kill()
			server.Wait()
			stopped = true
		}
	}
	defer stop()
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
		t.Fatal("source server not ready")
	}
	old, err := newDesktop(state, official)
	if err != nil {
		t.Fatal(err)
	}
	defer old.close()
	p, err := old.Save(Profile{Name: "旧缓存兼容验证", URL: "http://" + addr, Drive: drive})
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(drive+`\`, name))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("old mount read failed", err)
	}
	if err := old.Unmount(p.ID); err != nil {
		t.Fatal(err)
	}
	old.close()
	profiles, err := os.ReadFile(filepath.Join(state, "profiles.enc"))
	if err != nil {
		t.Fatal(err)
	}
	next, err := newDesktop(state, custom)
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()
	if err := next.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	// Populate only directory metadata. Do not read the file body in the new engine.
	if entries, err := os.ReadDir(drive + `\`); err != nil || len(entries) != 1 {
		t.Fatal("new directory metadata failed", err)
	}
	stop()
	got, err = os.ReadFile(filepath.Join(drive+`\`, name))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("old cached data not reused after engine change", err)
	}
	current, err := os.ReadFile(filepath.Join(state, "profiles.enc"))
	if err != nil || !bytes.Equal(profiles, current) {
		t.Fatal("profile bytes changed", err)
	}
	if err := next.Unmount(p.ID); err != nil {
		t.Fatal(err)
	}
	next.close()
	if _, err := os.Stat(drive + `\`); !os.IsNotExist(err) {
		t.Fatal("drive retained", err)
	}
	got, err = os.ReadFile(filepath.Join(source, name))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("source changed", err)
	}
	t.Log("PASS: official cached ranges reused by custom engine after online directory metadata; source/config unchanged; drive released")
}

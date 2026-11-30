package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

// Opt-in investigation: directly exercises the candidate engine, deliberately
// bypassing the unchanged client retiredDrives guard. All data and processes are
// isolated. Never calls unmount on a drive not created by this service.
func TestCandidateEngineMultiDiskReuse(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_REMOUNT_ENGINE")
	if engine == "" {
		t.Skip("explicit candidate engine required")
	}
	engine, err := filepath.Abs(engine)
	if err != nil {
		t.Fatal(err)
	}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	var drives []string
	for c := 'Z'; c >= 'D' && len(drives) < 2; c-- {
		if mask&(1<<uint(c-'A')) != 0 {
			continue
		}
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drives = append(drives, d)
		}
	}
	if len(drives) != 2 {
		t.Fatal("two unused drive letters required")
	}
	source := t.TempDir()
	data := bytes.Repeat([]byte("只读盘符复用 # %\n"), 65536)
	name := "验证 # %.bin"
	if err = os.WriteFile(filepath.Join(source, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	originalHash := sha256.Sum256(data)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	server := exec.Command(engine, "serve", "webdav", source, "--addr", addr)
	server.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	serverStopped := false
	stopServer := func() {
		if !serverStopped {
			server.Process.Kill()
			server.Wait()
			serverStopped = true
		}
	}
	defer stopServer()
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
		t.Fatal("isolated DAV not ready")
	}
	upstream, _ := url.Parse("http://" + addr)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	var writes, gets atomic.Int64
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			gets.Add(1)
		}
		switch r.Method {
		case "GET", "HEAD", "OPTIONS", "PROPFIND":
		default:
			writes.Add(1)
			http.Error(w, "read-only fixture", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	pid := s.cmd.Process.Pid
	useClient := os.Getenv("WEBDAVMOUNT_REMOUNT_CLIENT") == "1"
	if useClient && !s.safeDriveReuse {
		t.Fatal("release engine did not advertise the tested remount revision")
	}
	profiles := make([]Profile, 2)
	for i, d := range drives {
		p, e := s.Save(Profile{Name: fmt.Sprintf("隔离盘%d", i), URL: front.URL, Drive: d})
		if e != nil {
			t.Fatal(e)
		}
		profiles[i] = p
	}
	mount := func(p Profile) {
		t.Helper()
		if useClient {
			if err := s.Mount(p.ID); err != nil {
				t.Fatal(err)
			}
			return
		}
		_, e := s.call("mount/mount", map[string]any{"fs": p.ID + ":", "mountPoint": p.Drive, "mountType": "cmount", "mountOpt": map[string]any{"ReadOnly": true, "VolumeName": p.Name}, "vfsOpt": map[string]any{"ReadOnly": true, "CacheMode": 3, "HandleCaching": 0}})
		if e != nil {
			t.Fatal(e)
		}
	}
	read := func(p Profile) error {
		got, e := os.ReadFile(filepath.Join(p.Drive+`\`, name))
		if e != nil {
			return e
		}
		if !bytes.Equal(got, data) {
			return fmt.Errorf("different mounted content")
		}
		return nil
	}
	for _, p := range profiles {
		mount(p)
		if err = read(p); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	readerDone := make(chan error, 1)
	var reads atomic.Int64
	go func() {
		ticker := time.NewTicker(75 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				readerDone <- nil
				return
			case <-ticker.C:
				if e := read(profiles[1]); e != nil {
					readerDone <- e
					return
				}
				reads.Add(1)
			}
		}
	}()
	readerStopped := false
	stopReader := func() {
		if !readerStopped {
			cancel()
			e := <-readerDone
			readerStopped = true
			if e != nil {
				t.Error("other disk read interrupted:", e)
			}
		}
	}
	defer stopReader()
	var cycles []map[string]any
	for i := 0; i < 8; i++ {
		start := time.Now()
		if err = s.Unmount(profiles[0].ID); err != nil {
			t.Fatal(err)
		}
		mount(profiles[0])
		if err = read(profiles[0]); err != nil {
			t.Fatal("reused drive read", err)
		}
		state, e := s.call("mount/listmounts", nil)
		if e != nil {
			t.Fatal(e)
		}
		owned, e := identifiedMounts(state, profiles)
		if e != nil || len(owned) != 2 {
			t.Fatal("both drive registrations must survive", state, e)
		}
		if s.cmd.Process.Pid != pid {
			t.Fatal("engine unexpectedly restarted")
		}
		cycles = append(cycles, map[string]any{"cycle": i + 1, "elapsedMs": time.Since(start).Milliseconds(), "registered": len(owned)})
	}
	// Observe beyond cmount's delayed old-host cleanup window, while the other
	// disk keeps being read. This is a bounded stability check, not synchronization.
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		state, e := s.call("mount/listmounts", nil)
		if e != nil {
			t.Fatal(e)
		}
		owned, e := identifiedMounts(state, profiles)
		if e != nil || len(owned) != 2 {
			t.Fatal("late registry loss", state, e)
		}
		if e = read(profiles[0]); e != nil {
			t.Fatal(e)
		}
		time.Sleep(200 * time.Millisecond)
	}
	stopReader()
	if reads.Load() < 10 {
		t.Fatal("other disk was not exercised")
	}
	// The new instance must reuse cached bytes after source availability ends.
	for _, p := range profiles {
		if _, e := os.ReadDir(p.Drive + `\`); e != nil {
			t.Fatal(e)
		}
	}
	beforeOffline := gets.Load()
	stopServer()
	for _, p := range profiles {
		if e := read(p); e != nil {
			t.Fatal("cached read after source stopped", e)
		}
	}
	if gets.Load() != beforeOffline {
		t.Fatal("cached read attempted source GET")
	}
	if e := os.WriteFile(filepath.Join(drives[0]+`\`, "should-not-exist.txt"), []byte("forbidden"), 0600); e == nil {
		t.Fatal("read-only write unexpectedly succeeded")
	}
	s.close()
	for _, d := range drives {
		if _, e := os.Stat(d + `\`); !os.IsNotExist(e) {
			t.Fatal("owned drive retained after close", d, e)
		}
	}
	got, e := os.ReadFile(filepath.Join(source, name))
	if e != nil || sha256.Sum256(got) != originalHash {
		t.Fatal("fixture source changed", e)
	}
	entries, e := os.ReadDir(source)
	if e != nil || len(entries) != 1 || writes.Load() != 0 {
		t.Fatal("source writes observed", e, writes.Load())
	}
	result := map[string]any{"status": "PASS", "candidateEngine": engine, "cycles": cycles, "otherDiskReads": reads.Load(), "engineRestarted": false, "lateObservationSeconds": 25, "offlineCacheReads": 2, "sourceWrites": writes.Load(), "sourceHashUnchanged": true, "ownDrivesReleased": true, "productionGuardBypassedOnlyInTest": !useClient, "realProviderTested": false}
	if report := os.Getenv("WEBDAVMOUNT_REMOUNT_REPORT"); report != "" {
		out, _ := json.MarshalIndent(result, "", "  ")
		f, e := os.OpenFile(report, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.Write(out)
		ce := f.Close()
		if e != nil || ce != nil {
			t.Fatal(e, ce)
		}
	}
	t.Logf("PASS: 8 real WinFsp remounts, %d uninterrupted second-disk reads, retained registration/cache, source unchanged, own drives released", reads.Load())
}

package desktop

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutomaticRecoverySettingsDefaultPersistenceAndFailure(t *testing.T) {
	dir := t.TempDir()
	s := &DesktopService{dir: dir, autoRecovery: loadAutomaticRecovery(dir)}
	if s.AutoRecoveryInfo().Enabled {
		t.Fatal("default enabled")
	}
	if _, err := os.Stat(filepath.Join(dir, "recovery-settings.json")); !os.IsNotExist(err) {
		t.Fatal("read created settings")
	}
	if _, err := s.SaveAutoRecovery(true); err != nil {
		t.Fatal(err)
	}
	if !loadAutomaticRecovery(dir).enabled {
		t.Fatal("not persisted")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "recovery-settings.json"))
	if string(data) != `{"enabled":true}` {
		t.Fatal(string(data))
	}
	if _, err := s.SaveAutoRecovery(false); err != nil {
		t.Fatal(err)
	}
	if loadAutomaticRecovery(dir).enabled {
		t.Fatal("disable not persisted")
	}
	failDir := t.TempDir()
	os.Mkdir(filepath.Join(failDir, "recovery-settings.json"), 0700)
	s.dir = failDir
	if _, err := s.SaveAutoRecovery(true); err == nil || s.AutoRecoveryInfo().Enabled {
		t.Fatal("failed write enabled recovery")
	}
	for _, text := range []string{`{"enabled":true} trailing`, `{"enabled":true,"other":1}`, `{"enabled":null}`, `{}`, strings.Repeat(" ", 1025) + `{"enabled":true}`} {
		os.WriteFile(filepath.Join(dir, "recovery-settings.json"), []byte(text), 0600)
		c := loadAutomaticRecovery(dir)
		if c.enabled || c.warning == "" {
			t.Fatal("invalid settings accepted", text)
		}
	}
}

func TestAutomaticRecoveryRetryBoundariesAndCrashLoop(t *testing.T) {
	now := time.Now()
	r := recoveryRetry{}
	if r.due(now, false, false) {
		t.Fatal("no mounted intent should not restart")
	}
	if r.due(now, false, true) || r.next.Sub(now) != 5*time.Second {
		t.Fatal(r)
	}
	for attempt := 0; attempt < 3; attempt++ {
		if r.due(r.next.Add(-time.Nanosecond), false, true) {
			t.Fatal("too early")
		}
		now = r.next
		if !r.due(now, false, true) {
			t.Fatal("not due")
		}
		r.attempts++
		r.completed(now, false)
	}
	if !r.paused || r.due(now.Add(time.Hour), false, true) {
		t.Fatal("unbounded retries", r)
	}
	r = recoveryRetry{attempts: 3, stable: now}
	if r.due(now.Add(time.Second), false, true) || !r.paused {
		t.Fatal("successful rapid crash loop exceeded cap", r)
	}
	r = recoveryRetry{attempts: 2, stable: now}
	r.due(now.Add(time.Minute), true, true)
	if r.attempts != 0 {
		t.Fatal("stable interval did not reset")
	}
	r = recoveryRetry{attempts: 2, pending: true, next: now.Add(time.Minute)}
	r.due(now, true, false)
	if r.pending || r.attempts != 0 {
		t.Fatal("manual unmount intent did not clear retries")
	}
}

func automaticFakeService(t *testing.T, handler http.HandlerFunc) *DesktopService {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &DesktopService{dir: t.TempDir(), addr: server.URL, client: server.Client(), done: make(chan struct{}), autoRecovery: &automaticRecovery{enabled: true, retry: recoveryRetry{pending: true, next: time.Now().Add(-time.Second)}}, profiles: []Profile{{ID: "fixture", Name: "private-name", Password: "private-password", Drive: "C:"}}, desired: map[string]bool{"fixture": true}}
}

func TestAutomaticRecoveryBusyStartupClosingAndRetryCap(t *testing.T) {
	calls := 0
	s := automaticFakeService(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"mountPoints":[]}`)
	})
	// C: is intentionally occupied: never replace another disk during recovery.
	if _, err := os.Stat(`C:\`); err != nil {
		t.Skip("needs occupied C:")
	}
	_, finish, err := s.beginOperation("busy")
	if err != nil {
		t.Fatal(err)
	}
	s.automaticRecoveryTick(time.Now())
	if calls != 0 {
		t.Fatal("concurrent request")
	}
	finish()
	s.startupActive = true
	s.automaticRecoveryTick(time.Now())
	if calls != 0 {
		t.Fatal("startup overlap")
	}
	s.startupActive = false
	now := time.Now()
	for i := 0; i < 3; i++ {
		s.automaticRecoveryTick(now)
		now = now.Add(time.Minute)
	}
	info := s.AutoRecoveryInfo()
	if info.State != "paused" || info.Attempts != 3 || calls != 3 {
		t.Fatal(info, calls)
	}
	if !strings.HasPrefix(s.recovery["fixture"], "恢复失败：") {
		t.Fatal(s.recovery)
	}
	s.automaticRecoveryTick(now.Add(time.Hour))
	if calls != 3 {
		t.Fatal("retry after cap")
	}
	s.closing = true
	s.autoRecovery.retry = recoveryRetry{pending: true, next: now.Add(-time.Second)}
	s.automaticRecoveryTick(now)
	if calls != 3 {
		t.Fatal("recovery during exit")
	}
}

func TestAutomaticRecoveryActiveSnapshotAndCancellation(t *testing.T) {
	entered := make(chan struct{})
	s := automaticFakeService(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
	})
	done := make(chan struct{})
	go func() { defer close(done); s.automaticRecoveryTick(time.Now()) }()
	<-entered
	snapshot, err := s.Snapshot()
	if err != nil || snapshot["autoRecovering"] != true {
		t.Fatal(snapshot, err)
	}
	data, _ := json.Marshal(snapshot)
	if strings.Contains(string(data), "private-password") {
		t.Fatal("snapshot leaked password")
	}
	if _, err := s.SaveAutoRecovery(false); err == nil {
		t.Fatal("saving during active recovery")
	}
	s.CancelOperation()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("recovery did not cancel")
	}
	if s.AutoRecoveryInfo().Active {
		t.Fatal("stuck active state")
	}
}

func TestAutomaticRecoveryRealMonitorPreservesManualUnmountAndReadOnly(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("needs rclone")
	}
	source := t.TempDir()
	os.WriteFile(filepath.Join(source, "自动恢复.txt"), []byte("read-only recovery"), 0600)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	server := exec.Command(engine, "serve", "webdav", source, "--addr", addr)
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	for i := 0; i < 50; i++ {
		conn, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			conn.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.shutdown()
	drives := []string{}
	for c := 'Z'; c >= 'D' && len(drives) < 2; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drives = append(drives, d)
		}
	}
	if len(drives) < 2 {
		t.Fatal("needs two free letters")
	}
	a, err := s.Save(Profile{Name: "保留恢复", URL: "http://" + addr, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Save(Profile{Name: "手动卸载", URL: "http://" + addr, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Profile{a, b} {
		if err = s.Mount(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Unmount(b.ID); err != nil {
		t.Fatal(err)
	}
	s.cmd.Process.Kill()
	<-s.done
	s.automaticRecoveryTick(time.Now().Add(time.Hour))
	if s.engineOnline() || s.AutoRecoveryInfo().Enabled {
		t.Fatal("default-off restarted engine")
	}
	if _, err = s.SaveAutoRecovery(true); err != nil {
		t.Fatal(err)
	}
	s.startRecoveryMonitor()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		info := s.AutoRecoveryInfo()
		if info.Attempts == 1 && !info.Active && info.State == "watching" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	info := s.AutoRecoveryInfo()
	if info.Attempts != 1 || info.Active || info.State != "watching" {
		t.Fatal(info)
	}
	data, err := os.ReadFile(a.Drive + `\自动恢复.txt`)
	if err != nil || string(data) != "read-only recovery" {
		t.Fatal(string(data), err)
	}
	if _, err = os.Stat(b.Drive + `\`); !os.IsNotExist(err) {
		t.Fatal("manually unmounted connection restored", err)
	}
	if err = os.WriteFile(a.Drive+`\禁止写入.txt`, []byte("must fail"), 0600); err == nil {
		t.Fatal("restored mount became writable")
	}
	if _, err = os.Stat(filepath.Join(source, "禁止写入.txt")); !os.IsNotExist(err) {
		t.Fatal("source changed")
	}
	if _, err = s.SaveAutoRecovery(false); err != nil {
		t.Fatal(err)
	}
	if s.AutoRecoveryInfo().Enabled {
		t.Fatal("disable ignored")
	}
	s.lifeCancel()
	select {
	case <-s.autoRecovery.done:
	case <-time.After(2 * time.Second):
		t.Fatal("monitor did not stop on exit")
	}
}

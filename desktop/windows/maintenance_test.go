package desktop

import (
	"context"
	"encoding/json"
	"golang.org/x/sys/windows"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMaintenanceSettingsPersistFailAndDefault(t *testing.T) {
	dir := t.TempDir()
	s := &DesktopService{dir: dir, maintenance: loadMaintenance(dir)}
	if s.MaintenanceInfo().Settings != (MaintenanceSettings{}) {
		t.Fatal("default enabled")
	}
	if _, err := s.SaveMaintenance(MaintenanceSettings{EngineWatchdog: true}); err == nil {
		t.Fatal("watchdog without recovery")
	}
	s.autoRecovery = &automaticRecovery{enabled: true}
	want := MaintenanceSettings{true, true}
	if _, err := s.SaveMaintenance(want); err != nil {
		t.Fatal(err)
	}
	if loadMaintenance(dir).settings != want {
		t.Fatal("not persistent")
	}
	for _, data := range []string{`{}`, `{"remoteChecks":true,"engineWatchdog":null}`, `{"remoteChecks":true,"engineWatchdog":false,"extra":1}`, strings.Repeat(" ", 2049)} {
		os.WriteFile(filepath.Join(dir, "maintenance-settings.json"), []byte(data), 0600)
		got := loadMaintenance(dir)
		if got.settings != (MaintenanceSettings{}) || got.warning == "" {
			t.Fatal("invalid accepted")
		}
	}
	s.dir = t.TempDir()
	os.Mkdir(filepath.Join(s.dir, "maintenance-settings.json"), 0700)
	if _, err := s.SaveMaintenance(MaintenanceSettings{}); err == nil || s.MaintenanceInfo().Settings != want {
		t.Fatal("failed write changed settings")
	}
}

func TestMaintenanceSuspendedEngineRestoresRealReadOnlyMount(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("needs rclone")
	}
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, err := os.Stat(d + `\`); os.IsNotExist(err) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Skip("no free drive")
	}
	source := t.TempDir()
	os.WriteFile(filepath.Join(source, "验证.txt"), []byte("watchdog-restored"), 0600)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	server := exec.Command(engine, "serve", "webdav", source, "--addr", addr)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	for i := 0; i < 50; i++ {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	p, err := s.Save(Profile{Name: "无响应恢复验证", URL: "http://" + addr, Drive: drive})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	defer s.Unmount(p.ID)
	if _, err = s.SaveAutoRecovery(true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveMaintenance(MaintenanceSettings{EngineWatchdog: true}); err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(s.cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	ntdll := windows.NewLazySystemDLL("ntdll.dll")
	suspend := ntdll.NewProc("NtSuspendProcess")
	resume := ntdll.NewProc("NtResumeProcess")
	status, _, _ := suspend.Call(uintptr(handle))
	if status != 0 {
		t.Fatalf("suspend owned engine status %x", status)
	}
	defer resume.Call(uintptr(handle))
	oldDone := s.done
	s.maintenance.timeout = 30 * time.Millisecond
	now := time.Now()
	for i := 0; i < 3; i++ {
		s.maintenanceTick(now.Add(time.Duration(i) * 15 * time.Second))
	}
	select {
	case <-oldDone:
	case <-time.After(2 * time.Second):
		t.Fatal("suspended engine was not stopped")
	}
	s.automaticRecoveryTick(now.Add(time.Minute))
	s.automaticRecoveryTick(now.Add(time.Minute + 6*time.Second))
	if !s.engineOnline() {
		t.Fatal("replacement not online")
	}
	data, err := os.ReadFile(drive + `\验证.txt`)
	if err != nil || string(data) != "watchdog-restored" {
		t.Fatal("read after recovery", string(data), err, s.recovery)
	}
	if err = os.WriteFile(drive+`\blocked.txt`, []byte("no"), 0600); err == nil {
		t.Fatal("restored drive became writable")
	}
	if _, err = os.Stat(filepath.Join(source, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatal("source changed")
	}
}
func TestMaintenanceRemoteBackoffIsolationAndReadOnly(t *testing.T) {
	var calls atomic.Int32
	offline := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var input map[string]any
		json.NewDecoder(r.Body).Decode(&input)
		if r.URL.Path != "/operations/stat" || input["remote"] != "" {
			t.Errorf("unexpected operation %s %#v", r.URL.Path, input)
		}
		calls.Add(1)
		if offline {
			w.WriteHeader(503)
			io.WriteString(w, `{"error":"private-password"}`)
		} else {
			io.WriteString(w, `{"item":{"IsDir":true}}`)
		}
	}))
	defer server.Close()
	s := &DesktopService{addr: server.URL, client: server.Client(), done: make(chan struct{}), maintenance: loadMaintenance(t.TempDir()), profiles: []Profile{{ID: "a", Password: "private-password"}, {ID: "b"}}, desired: map[string]bool{"a": true}}
	now := time.Now()
	s.maintenanceTick(now)
	if calls.Load() != 0 {
		t.Fatal("default polls")
	}
	s.maintenance.settings.RemoteChecks = true
	s.maintenanceTick(now)
	p := s.MaintenanceInfo().Connections["a"]
	if p.Failures != 1 || p.State != "offline" || strings.Contains(p.Message, "private-password") {
		t.Fatal(p)
	}
	s.maintenanceTick(now.Add(29 * time.Second))
	if calls.Load() != 1 {
		t.Fatal("too early")
	}
	s.maintenanceTick(now.Add(30 * time.Second))
	p = s.MaintenanceInfo().Connections["a"]
	if p.Failures != 2 || p.next.Sub(now.Add(30*time.Second)) != time.Minute {
		t.Fatal(p)
	}
	offline = false
	s.maintenanceTick(p.next)
	p = s.MaintenanceInfo().Connections["a"]
	if p.State != "online" || p.Failures != 0 || !strings.Contains(p.Message, "已恢复") {
		t.Fatal(p)
	}
	delete(s.desired, "a")
	s.maintenanceTick(now.Add(time.Hour))
	if len(s.MaintenanceInfo().Connections) != 0 || calls.Load() != 3 {
		t.Fatal("unmounted profile still polled")
	}
}
func TestMaintenanceSkipsBusyStartupExitAndCancels(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		calls.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &DesktopService{lifeCtx: ctx, addr: server.URL, client: server.Client(), done: make(chan struct{}), maintenance: loadMaintenance(t.TempDir()), profiles: []Profile{{ID: "a"}}, desired: map[string]bool{"a": true}}
	s.maintenance.settings.RemoteChecks = true
	s.maintenance.timeout = 40 * time.Millisecond
	_, finish, _ := s.beginOperation("busy")
	s.maintenanceTick(time.Now())
	finish()
	s.startupActive = true
	s.maintenanceTick(time.Now())
	s.startupActive = false
	s.closing = true
	s.maintenanceTick(time.Now())
	s.closing = false
	if calls.Load() != 0 {
		t.Fatal("probe overlapped lifecycle")
	}
	start := time.Now()
	s.maintenanceTick(time.Now())
	if time.Since(start) > time.Second || s.MaintenanceInfo().Connections["a"].Failures != 1 {
		t.Fatal("timeout unbounded")
	}
	cancel()
	before := s.MaintenanceInfo().Connections["a"]
	s.maintenanceTick(time.Now().Add(time.Hour))
	after := s.MaintenanceInfo().Connections["a"]
	if before.CheckedAt != after.CheckedAt {
		t.Fatal("canceled monitor changed status")
	}
}
func TestMaintenanceSleepHelper(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_WATCHDOG_HELPER") == "1" {
		time.Sleep(time.Hour)
	}
}

func TestPrepareMaintenanceUIFixture(t *testing.T) {
	root := os.Getenv("WEBDAVMOUNT_MAINTENANCE_UI_ROOT")
	if root == "" {
		t.Skip("UI fixture not requested")
	}
	workspace, _ := filepath.Abs("testdata")
	absolute, _ := filepath.Abs(root)
	if !strings.HasPrefix(absolute, workspace+string(os.PathSeparator)) || !strings.HasPrefix(filepath.Base(absolute), "maintenance-ui-") {
		t.Fatal("fixture must be a dedicated testdata directory")
	}
	engine, _ := filepath.Abs("bin/rclone.exe")
	s, err := newDesktop(filepath.Join(absolute, "state"), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if len(s.profiles) != 0 {
		t.Fatal("fixture state not empty")
	}
	if _, err = s.Save(Profile{Name: "连接维护本机验证", URL: os.Getenv("WEBDAVMOUNT_GUI_URL"), Drive: "Z:"}); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(s.cacheRoot, 0700)
	old := filepath.Join(absolute, "retained", s.customCacheDirectoryName())
	os.MkdirAll(filepath.Join(old, "vfs"), 0700)
	os.WriteFile(filepath.Join(old, "vfs", "fixture.txt"), []byte("fixture cache"), 0600)
	os.WriteFile(filepath.Join(old, "保留说明.txt"), []byte("must remain"), 0600)
	if err = s.RememberCacheDirectory(old); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenanceAuthenticationPausesUntilExplicitSuccessfulRead(t *testing.T) {
	var calls atomic.Int32
	var reject atomic.Bool
	reject.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		calls.Add(1)
		if reject.Load() {
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"private-password"}`)
			return
		}
		if r.URL.Path == "/operations/list" {
			io.WriteString(w, `{"list":[]}`)
		} else {
			io.WriteString(w, `{"item":{"IsDir":true}}`)
		}
	}))
	defer server.Close()
	s := &DesktopService{addr: server.URL, client: server.Client(), done: make(chan struct{}), maintenance: loadMaintenance(t.TempDir()), profiles: []Profile{{ID: "a"}}, desired: map[string]bool{"a": true}}
	s.maintenance.settings.RemoteChecks = true
	now := time.Now()
	s.maintenanceTick(now)
	if s.MaintenanceInfo().Connections["a"].State != "paused" {
		t.Fatal("auth did not pause")
	}
	s.maintenanceTick(now.Add(24 * time.Hour))
	if calls.Load() != 1 {
		t.Fatal("background retried invalid credentials")
	}
	reject.Store(false)
	if _, err := s.Browse("a", ""); err != nil {
		t.Fatal(err)
	}
	p := s.MaintenanceInfo().Connections["a"]
	if p.State != "online" || p.Failures != 0 {
		t.Fatal("explicit read did not resume", p)
	}
}
func TestMaintenanceWatchdogConfirmsThreeMissesAndResets(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if fail.Load() {
			<-r.Context().Done()
			return
		}
		io.WriteString(w, `{"version":"fixture"}`)
	}))
	defer server.Close()
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "-test.run=^TestMaintenanceSleepHelper$")
	cmd.Env = append(os.Environ(), "WEBDAVMOUNT_WATCHDOG_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	defer func() { cmd.Process.Kill(); <-done }()
	s := &DesktopService{cmd: cmd, done: done, addr: server.URL, client: server.Client(), autoRecovery: &automaticRecovery{enabled: true}, maintenance: loadMaintenance(t.TempDir()), profiles: []Profile{{ID: "a"}}, desired: map[string]bool{"a": true}}
	s.maintenance.settings.EngineWatchdog = true
	s.maintenance.timeout = 20 * time.Millisecond
	now := time.Now()
	s.maintenanceTick(now)
	s.maintenanceTick(now.Add(15 * time.Second))
	select {
	case <-done:
		t.Fatal("killed before third miss")
	default:
	}
	fail.Store(false)
	s.maintenanceTick(now.Add(30 * time.Second))
	if s.maintenance.misses != 0 {
		t.Fatal("success didn't reset misses")
	}
	fail.Store(true)
	s.writable.Store(&writableSession{ID: "writable-fixture"})
	for i := 3; i < 6; i++ {
		s.maintenanceTick(now.Add(time.Duration(i) * 15 * time.Second))
	}
	if !s.engineOnline() {
		t.Fatal("watchdog stopped the engine during a writable session")
	}
	if status := s.MaintenanceInfo().WatchdogMessage; !strings.Contains(status, "保护可写") {
		t.Fatal("watchdog did not explain its restart deferral", status)
	}
	// Read-only recovery must again require three fresh failures.
	s.writable.Store(nil)
	for i := 6; i < 8; i++ {
		s.maintenanceTick(now.Add(time.Duration(i) * 15 * time.Second))
		if !s.engineOnline() {
			t.Fatal("watchdog reused failures from the protected writable session")
		}
	}
	s.maintenanceTick(now.Add(8 * 15 * time.Second))
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("hung engine not stopped")
	}
}

func TestMaintenanceRealWebDAVOutageAndReturn(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("needs rclone")
	}
	var offline atomic.Bool
	var unauthorized atomic.Bool
	var requests atomic.Int32
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		requests.Add(1)
		if unauthorized.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if offline.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(207)
		io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype><d:getlastmodified>Mon, 16 Nov 2026 00:00:00 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
	}))
	defer dav.Close()
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	p, err := s.Save(Profile{Name: "本机维护验证", URL: dav.URL, Drive: "Z:"})
	if err != nil {
		t.Fatal(err)
	}
	s.maintenance.settings.RemoteChecks = true
	if _, err := s.RetryMountConnection(p.ID); err == nil || requests.Load() != 0 {
		t.Fatal("retry probed an inactive connection", err)
	}
	s.desired = map[string]bool{p.ID: true}
	s.maintenance.timeout = 500 * time.Millisecond
	now := time.Now()
	s.maintenanceTick(now)
	if s.MaintenanceInfo().Connections[p.ID].State != "online" {
		t.Fatal(s.MaintenanceInfo())
	}
	before := requests.Load()
	offline.Store(true)
	s.maintenanceTick(now.Add(time.Minute))
	if s.MaintenanceInfo().Connections[p.ID].State != "offline" || requests.Load() <= before {
		t.Fatal("outage not observed", s.MaintenanceInfo(), requests.Load(), before)
	}
	offline.Store(false)
	s.maintenanceTick(now.Add(10 * time.Minute))
	if s.MaintenanceInfo().Connections[p.ID].State != "online" {
		t.Fatal("return not observed", s.MaintenanceInfo())
	}
	unauthorized.Store(true)
	ret, err := s.RetryMountConnection(p.ID)
	if err != nil || ret.Connections[p.ID].State != "paused" || ret.Connections[p.ID].NextRetry != "" {
		t.Fatalf("authentication failure did not pause background checks: %+v, %v", ret.Connections[p.ID], err)
	}
	unauthorized.Store(false)
	before = requests.Load()
	s.maintenanceTick(now.Add(20 * time.Minute))
	if requests.Load() != before {
		t.Fatal("automatic check retried a paused connection")
	}
	ret, err = s.RetryMountConnection(p.ID)
	if err != nil || ret.Connections[p.ID].State != "online" || ret.Connections[p.ID].Failures != 0 || requests.Load() <= before {
		t.Fatalf("manual retry did not restore the connection status: %+v, %v", ret.Connections[p.ID], err)
	}
	t.Log("manual retry resumed a paused authentication check without waiting for backoff")
}

package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartupPresetSettingsAndInvalidSelections(t *testing.T) {
	s := favoriteTestService(t)
	s.profiles[0].AutoMount = true
	id, _, targets, err := s.startupSelectionLocked()
	if err != nil || id != "" || len(targets) != 1 || targets[0].ID != s.profiles[0].ID {
		t.Fatal("default must use per-connection startup settings", id, targets, err)
	}
	preset, err := s.SaveMountPreset("", "办公", []string{"one", "two"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SaveStartupPreset(preset.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteMountPreset(preset.ID); err == nil {
		t.Fatal("the current startup preset could be deleted")
	}
	renamed, err := s.SaveMountPreset(preset.ID, "办公与资料", preset.ConnectionIDs)
	if err != nil || s.StartupPreset().ID != renamed.ID {
		t.Fatal("editing a preset disconnected the startup selection", err)
	}
	originalDrive := s.profiles[1].Drive
	s.profiles[1].Drive = s.profiles[0].Drive
	if _, _, targets, err = s.startupSelectionLocked(); err == nil || !strings.Contains(err.Error(), "重复盘符") || len(targets) != 0 {
		t.Fatal("duplicate drives must stop the startup preset", targets, err)
	}
	s.profiles[1].Drive = originalDrive
	s.profiles = s.profiles[:1]
	if _, _, targets, err = s.startupSelectionLocked(); err == nil || len(targets) != 0 {
		t.Fatal("missing member fell back to another startup selection", targets, err)
	}
	if err = s.SaveStartupPreset(randomID()); err == nil || s.StartupPreset().ID != preset.ID {
		t.Fatal("invalid change replaced the current startup preset", err)
	}
	if err = os.WriteFile(filepath.Join(s.dir, startupPresetFile), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	s.startAutoMount()
	<-s.startupDone
	if report := s.StartupMountTasks(); report.Active || report.Warning == "" || len(report.Items) != 0 {
		t.Fatal("corrupt setting did not stop startup jobs", report)
	}
	if err = s.SaveStartupPreset(""); err != nil || s.StartupPreset() != (StartupPresetSetting{}) {
		t.Fatal("could not restore per-connection startup", err)
	}
	if err = s.DeleteMountPreset(preset.ID); err != nil {
		t.Fatal(err)
	}
}

func TestStartupPresetWinFspRestartRetryAndFallback(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	service := migrationTestDesktop(t)
	other := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 3 {
		t.Fatal("three unused drive letters required", err)
	}
	const file = "启动方案.txt"
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, file), []byte("startup preset"), 0600); err != nil {
		t.Fatal(err)
	}
	engine := service.cmd.Path
	endpoint := startConnectionAcceptanceDAV(t, engine, source)
	save := func(s *DesktopService, name, drive string, auto bool) Profile {
		t.Helper()
		profile, err := s.Save(Profile{Name: name, Drive: drive, URL: endpoint, AutoMount: auto})
		if err != nil {
			t.Fatal(err)
		}
		return profile
	}
	p1 := save(service, "资料", drives[0], false)
	p2 := save(service, "照片", drives[1], false)
	fallback := save(service, "个人", drives[2], true)
	foreign := save(other, "外部", drives[1], false)
	preset, err := service.SaveMountPreset("", "办公", []string{p1.ID, p2.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SaveStartupPreset(preset.ID); err != nil {
		t.Fatal(err)
	}
	if err = other.Mount(foreign.ID); err != nil {
		t.Fatal(err)
	}
	if pending := service.StartupMountTasks(); len(pending.Items) != 0 {
		t.Fatal("saving triggered immediate mounting", pending)
	}
	dir := service.dir
	service.close()
	restart := func() *DesktopService {
		t.Helper()
		s, err := newDesktop(dir, engine)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		s.startAutoMount()
		select {
		case <-s.startupDone:
		case <-time.After(20 * time.Second):
			t.Fatal("startup mounts did not finish")
		}
		return s
	}
	service = restart()
	report := service.StartupMountTasks()
	if report.PresetName != "办公" || len(report.Items) != 2 || report.Items[0].ID != p1.ID ||
		report.Items[0].State != "mounted" || report.Items[1].ID != p2.ID || report.Items[1].State != "failed" {
		t.Fatal(report)
	}
	verify := func(drive string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(drive+`\`, file))
		if err != nil || string(got) != "startup preset" {
			t.Fatal(drive, string(got), err)
		}
	}
	verify(p1.Drive)
	verify(foreign.Drive)
	if err = service.SaveStartupPreset(""); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RetryFailedStartupMounts(); err == nil || !strings.Contains(err.Error(), "启动挂载方式已更改") {
		t.Fatal("retry accepted a task from the previous startup mode", err)
	}
	if err = service.SaveStartupPreset(preset.ID); err != nil {
		t.Fatal(err)
	}
	if err = other.Unmount(foreign.ID); err != nil {
		t.Fatal(err)
	}
	retried, err := service.RetryFailedStartupMounts()
	if err != nil || len(retried.Items) != 1 || retried.Items[0].ID != p2.ID || retried.Items[0].State != "success" {
		t.Fatal(retried, err)
	}
	verify(p2.Drive)
	if err = service.SaveStartupPreset(""); err != nil {
		t.Fatal(err)
	}
	verify(p1.Drive)
	verify(p2.Drive)
	service.close()
	service = restart()
	report = service.StartupMountTasks()
	if report.PresetName != "" || len(report.Items) != 1 || report.Items[0].ID != fallback.ID || report.Items[0].State != "mounted" {
		t.Fatal(report)
	}
	verify(fallback.Drive)
}

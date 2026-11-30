package desktop

import "testing"

func TestTrayShortcutRetainsLatestRequestAndConsumesOnce(t *testing.T) {
	s := &DesktopService{}
	if got := s.TakeTrayShortcut(); got != "" {
		t.Fatal("new service has a pending shortcut", got)
	}
	s.trayShortcuts.request(trayMountedDrives)
	s.trayShortcuts.request(trayPresetSwitch)
	if got := s.TakeTrayShortcut(); got != "preset-switch" {
		t.Fatal("latest request was lost", got)
	}
	if got := s.TakeTrayShortcut(); got != "" {
		t.Fatal("request was delivered twice", got)
	}
	s.trayShortcuts.request(trayMountPresets)
	if got := s.TakeTrayShortcut(); got != "mount-presets" {
		t.Fatal("preset manager request was lost", got)
	}
	s.trayShortcuts.request(trayMountedDrives)
	if got := s.TakeTrayShortcut(); got != "mounted-drives" {
		t.Fatal("mounted drives request was lost", got)
	}
}

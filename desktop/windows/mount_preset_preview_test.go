package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMountPresetPreviewExplainsConflictsAndOwnership(t *testing.T) {
	preset := MountPreset{ID: "preset", Name: "工作"}
	profiles := []Profile{
		{ID: "first", Name: "一", Drive: "W:"},
		{ID: "second", Name: "二", Drive: "w:"},
		{ID: "foreign", Drive: "X:"},
		{ID: "windows", Drive: "Y:"},
		{ID: "retired", Drive: "Z:"},
		{ID: "free", Drive: "V:"},
	}
	mounts := []map[string]any{
		{"MountPoint": "W:", "ProfileID": "first"},
		{"MountPoint": "X:", "ProfileID": "outside"},
	}
	occupied := []string{"W:", "X:", "Y:"}
	retired := map[string]bool{"Z:": true}
	plan := planMountPreset(preset, profiles, mounts, occupied, retired, true)
	reasons := []string{"重复", "重复", "其他连接", "Windows", "重新挂载", "将挂载"}
	for i, item := range plan.Items {
		if !strings.Contains(item.Message, reasons[i]) {
			t.Fatal("unexpected row", i, item)
		}
	}
	if plan.Ready != 1 || plan.Blocked != 5 {
		t.Fatal(plan)
	}
	unmount := planMountPreset(preset, profiles, mounts, occupied, retired, false)
	if unmount.Ready != 1 || unmount.Blocked != 0 || unmount.Items[0].State != "ready" ||
		unmount.Items[1].State != "skipped" || unmount.Items[2].State != "skipped" || unmount.Revision == plan.Revision {
		t.Fatal(unmount)
	}
}

func TestMountPresetPreviewWinFspRejectsStaleDriveAndProtectsForeignMount(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	service := migrationTestDesktop(t)
	foreign := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two unused drive letters required", err)
	}
	const file = "方案盘符.txt"
	root := t.TempDir()
	for _, name := range []string{"first", "second", "outside"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := startConnectionAcceptanceDAV(t, service.cmd.Path, root)
	save := func(s *DesktopService, name, drive string) Profile {
		t.Helper()
		p, err := s.Save(Profile{Name: name, URL: endpoint + "/" + name + "/", Drive: drive})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := save(service, "first", drives[0])
	second := save(service, "second", drives[1])
	outsider := save(foreign, "outside", drives[1])
	preset, err := service.SaveMountPreset("", "测试方案", []string{first.ID, second.ID})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := service.PreviewMountPreset(preset.ID, true)
	if err != nil || preview.Ready != 2 || preview.Blocked != 0 {
		t.Fatal(preview, err)
	}
	if err := foreign.Mount(outsider.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyMountPreset(preset.ID, true, preview.Revision); err == nil || !strings.Contains(err.Error(), "已变化") {
		t.Fatal("stale confirmation accepted", err)
	}
	conflict, err := service.PreviewMountPreset(preset.ID, true)
	if err != nil || conflict.Ready != 1 || conflict.Blocked != 1 || !strings.Contains(conflict.Items[1].Message, "Windows") {
		t.Fatal(conflict, err)
	}
	if _, err := service.ApplyMountPreset(preset.ID, true, conflict.Revision); err == nil {
		t.Fatal("current conflicting preview accepted")
	}
	if _, err := service.RunMountPreset(preset.ID, true); err == nil {
		t.Fatal("conflicting preset bypassed preview guard")
	}
	occupied, err := occupiedWindowsDrives()
	if err != nil || slices.Contains(occupied, first.Drive) {
		t.Fatal("unrelated free member was mounted", occupied, err)
	}
	verify := func(p Profile) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(p.Drive+`\`, file))
		if err != nil || string(data) != p.Name {
			t.Fatal(p.Drive, string(data), err)
		}
	}
	verify(outsider)
	if err := foreign.Unmount(outsider.ID); err != nil {
		t.Fatal(err)
	}
	ready, err := service.PreviewMountPreset(preset.ID, true)
	if err != nil || ready.Ready != 2 || ready.Blocked != 0 {
		t.Fatal(ready, err)
	}
	result, err := service.ApplyMountPreset(preset.ID, true, ready.Revision)
	if err != nil || len(result.Items) != 2 || result.Items[0].State != "success" || result.Items[1].State != "success" {
		t.Fatal(result, err)
	}
	verify(first)
	verify(second)
	unmount, err := service.PreviewMountPreset(preset.ID, false)
	if err != nil || unmount.Ready != 2 {
		t.Fatal(unmount, err)
	}
	if _, err := service.ApplyMountPreset(preset.ID, true, unmount.Revision); err == nil {
		t.Fatal("confirmation accepted for wrong action")
	}
	result, err = service.ApplyMountPreset(preset.ID, false, unmount.Revision)
	if err != nil || len(result.Items) != 2 || result.Items[0].State != "success" || result.Items[1].State != "success" {
		t.Fatal(result, err)
	}
	t.Log("stale and blocked confirmations left both profiles untouched; fresh mount and unmount succeeded")
}

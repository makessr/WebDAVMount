package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMountPresetSwitchPlanAndPairRollback(t *testing.T) {
	source := MountPreset{ID: "source"}
	target := MountPreset{ID: "target"}
	old := Profile{ID: "old", Name: "旧网盘", Drive: "Y:"}
	newDrive := Profile{ID: "new", Name: "新网盘", Drive: "Y:"}
	shared := Profile{ID: "shared", Drive: "W:"}
	free := Profile{ID: "free", Drive: "V:"}
	extra := Profile{ID: "extra", Drive: "T:"}
	mounts := []map[string]any{
		{"MountPoint": "Y:", "ProfileID": old.ID},
		{"MountPoint": "W:", "ProfileID": shared.ID},
		{"MountPoint": "T:", "ProfileID": extra.ID},
		{"MountPoint": "X:", "ProfileID": "unrelated"},
	}
	from := []Profile{old, shared, extra}
	to := []Profile{newDrive, shared, free}
	occupied := []string{"X:", "Y:", "W:", "T:"}
	preview, steps := planMountPresetSwitch(source, target, from, to, mounts, occupied, nil, true)
	if preview.Blocked != 0 || preview.Ready != 4 || !slices.Equal(steps, []mountPresetSwitchStep{{mountID: "free"}, {mountID: "new", unmountID: "old"}, {unmountID: "extra"}}) {
		t.Fatal(preview, steps)
	}
	if previous, _ := planMountPresetSwitch(source, target, from, to, mounts, occupied, nil, false); previous.Blocked != 1 || previous.Revision == preview.Revision {
		t.Fatal("unsupported immediate reuse was offered", previous)
	}
	unrelated := Profile{ID: "unrelated-target", Drive: "X:"}
	if blocked, _ := planMountPresetSwitch(source, target, from, append(to, unrelated), mounts, occupied, nil, true); blocked.Blocked != 1 {
		t.Fatal("out-of-scope drive was treated as reusable", blocked)
	}
	var calls []string
	mount := func(id string) error {
		calls = append(calls, "mount "+id)
		if id == "new" {
			return errors.New("fixture mount failed")
		}
		return nil
	}
	unmount := func(id string) error {
		calls = append(calls, "unmount "+id)
		return nil
	}
	report := executeMountPresetSwitch(context.Background(), preview, steps, mount, unmount)
	if !slices.Equal(calls, []string{"mount free", "unmount old", "mount new", "mount old"}) {
		t.Fatal(calls)
	}
	got := map[string]string{}
	for _, item := range report.Items {
		got[item.ID] = item.State
	}
	if got["new"] != "failed" || got["old"] != "skipped" || got["extra"] != "skipped" || got["free"] != "success" {
		t.Fatal(report)
	}
}

func TestMountPresetSwitchWinFspPreservesScopeAndReusesLetter(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	s := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 5 {
		t.Fatal("five unused drive letters required", err)
	}
	const file = "方案内容.txt"
	root := t.TempDir()
	for _, name := range []string{"old", "new", "shared", "free", "extra", "outside"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := startConnectionAcceptanceDAV(t, s.cmd.Path, root)
	save := func(name, drive string) Profile {
		t.Helper()
		p, err := s.Save(Profile{Name: name, URL: endpoint + "/" + name + "/", Drive: drive})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	old, swapped := save("old", drives[0]), save("new", drives[0])
	shared, free := save("shared", drives[1]), save("free", drives[2])
	extra, outside := save("extra", drives[3]), save("outside", drives[4])
	for _, p := range []Profile{old, shared, outside} {
		if err := s.Mount(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	savePreset := func(name string, ids ...string) MountPreset {
		t.Helper()
		preset, err := s.SaveMountPreset("", name, ids)
		if err != nil {
			t.Fatal(err)
		}
		return preset
	}
	source := savePreset("白天", old.ID, shared.ID, extra.ID)
	target := savePreset("晚上", swapped.ID, shared.ID, free.ID)
	inspect := func() MountPresetSwitchPreview {
		t.Helper()
		preview, err := s.PreviewMountPresetSwitch(source.ID, target.ID)
		if err != nil || preview.Blocked != 0 {
			t.Fatal(preview, err)
		}
		return preview
	}
	preview := inspect()
	if err := s.Mount(extra.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyMountPresetSwitch(source.ID, target.ID, preview.Revision); err == nil || !strings.Contains(err.Error(), "已变化") {
		t.Fatal("stale switch was accepted", err)
	}
	hold, err := os.Open(filepath.Join(shared.Drive+`\`, file))
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	preview = inspect()
	report, err := s.ApplyMountPresetSwitch(source.ID, target.ID, preview.Revision)
	if err != nil || report.Cancelled || len(report.Items) != 5 {
		t.Fatal(report, err)
	}
	for _, item := range report.Items {
		if item.ID == shared.ID && item.State == "skipped" || item.ID != shared.ID && item.State == "success" {
			continue
		}
		t.Fatal(item)
	}
	buf := make([]byte, 6)
	if n, err := hold.ReadAt(buf, 0); n != len(buf) || err != nil || string(buf) != "shared" {
		t.Fatal("existing handle on shared drive stopped reading", string(buf), err)
	}
	for _, p := range []Profile{swapped, shared, free, outside} {
		content, err := os.ReadFile(filepath.Join(p.Drive+`\`, file))
		if err != nil || string(content) != p.Name {
			t.Fatal(p, string(content), err)
		}
	}
	occupied, err := occupiedWindowsDrives()
	if err != nil || slices.Contains(occupied, extra.Drive) {
		t.Fatal("source-only letter remained assigned", occupied, err)
	}
}

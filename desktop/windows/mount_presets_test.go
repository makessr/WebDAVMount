package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMountPresetPersistenceAndMissingMembers(t *testing.T) {
	s := favoriteTestService(t)
	name := "工作常用"
	preset, err := s.SaveMountPreset("", " "+name+" ", []string{"two", "one"})
	if err != nil || preset.Name != name || preset.ID == "" {
		t.Fatal(preset, err)
	}
	path := filepath.Join(s.dir, "mount-presets.enc")
	protected, err := os.ReadFile(path)
	if err != nil || bytes.Contains(protected, []byte(name)) {
		t.Fatal("preset was not encrypted", err)
	}
	reopened := &DesktopService{dir: s.dir, profiles: s.profiles}
	got, err := reopened.MountPresets()
	if err != nil || len(got) != 1 || got[0].ID != preset.ID || !slices.Equal(got[0].ConnectionIDs, []string{"two", "one"}) {
		t.Fatal(got, err)
	}
	if _, err := reopened.SaveMountPreset("", name, []string{"one"}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if _, err := reopened.SaveMountPreset(preset.ID, name, []string{"one", "one"}); err == nil {
		t.Fatal("duplicate member accepted")
	}
	reopened.profiles = reopened.profiles[:1]
	if _, err = reopened.RunMountPreset(preset.ID, true); err == nil || !strings.Contains(err.Error(), "已删除") {
		t.Fatal("missing member did not stop the entire preset", err)
	}
	if _, err = reopened.SaveMountPreset(preset.ID, "常用资料", []string{"one"}); err != nil {
		t.Fatal(err)
	}
	if err = reopened.DeleteMountPreset(preset.ID); err != nil {
		t.Fatal(err)
	}
	if got, err = reopened.MountPresets(); err != nil || len(got) != 0 || len(reopened.profiles) != 1 {
		t.Fatal("deleting a preset touched profiles", got, err)
	}
}

func TestMountPresetCorruptStorageIsPreserved(t *testing.T) {
	s := favoriteTestService(t)
	path := filepath.Join(s.dir, "mount-presets.enc")
	damaged := []byte("invalid encrypted settings")
	if err := os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMountPreset("", "方案", []string{"one"}); err == nil {
		t.Fatal("corrupt settings silently replaced")
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, damaged) {
		t.Fatal("original settings lost", err)
	}
}

func TestMountPresetWinFspIsolationAfterRename(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	s := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 3 {
		t.Fatal("three unused drive letters required", err)
	}
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "资料.txt"), []byte("read-only test"), 0600); err != nil {
		t.Fatal(err)
	}
	url := startConnectionAcceptanceDAV(t, s.cmd.Path, source)
	member, err := s.Save(Profile{Name: "原连接", URL: url, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	outside, err := s.Save(Profile{Name: "其他网盘", URL: url, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	preset, err := s.SaveMountPreset("", "常用", []string{member.ID})
	if err != nil {
		t.Fatal(err)
	}
	originalID := member.ID
	member.Name, member.Drive = "改名后的连接", drives[2]
	member, err = s.Save(member)
	if err != nil || member.ID == originalID || member.presetIdentity() != originalID {
		t.Fatal("stable preset identifier lost", member, err)
	}
	if err := s.Mount(outside.ID); err != nil {
		t.Fatal(err)
	}
	result, err := s.RunMountPreset(preset.ID, true)
	if err != nil || len(result.Items) != 1 || result.Items[0].State != "success" || result.Items[0].ID != member.ID {
		t.Fatal("preset did not resolve current identifier", result, err)
	}
	if data, err := os.ReadFile(member.Drive + `\资料.txt`); err != nil || string(data) != "read-only test" {
		t.Fatal("updated member not readable", err)
	}
	if result, err = s.RunMountPreset(preset.ID, false); err != nil || len(result.Items) != 1 || result.Items[0].State != "success" {
		t.Fatal("preset unmount failed", result, err)
	}
	if _, err := os.ReadFile(outside.Drive + `\资料.txt`); err != nil {
		t.Fatal("unrelated mount was touched", err)
	}
}

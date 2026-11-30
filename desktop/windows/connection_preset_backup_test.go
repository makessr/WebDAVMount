package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"webdavmount/internal/connectionbackup"
)

func TestWorkspacePresetBackupAndRestore(t *testing.T) {
	source, _ := importService(t)
	source.profiles = []Profile{
		{ID: "old", PresetKey: "stable", Name: "工作资料", URL: "https://one.example.test/", Drive: "T:"},
		{ID: "other", Name: "家庭资料", URL: "https://two.example.test/", Drive: "U:"},
	}
	if _, err := source.SaveMountPreset("", "常用", []string{"other", "stable"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "full.wdmconnections")
	partial := filepath.Join(t.TempDir(), "part.wdmconnections")
	source.chooseConnectionExport = func() (string, error) { return partial, nil }
	if got, err := source.ExportWorkspaceBackup([]string{"old"}, connectionTestPassword, false); err != nil || got.PresetCount != 0 {
		t.Fatal("partial export included a preset", got, err)
	}
	source.chooseConnectionExport = func() (string, error) { return file, nil }
	if got, err := source.ExportWorkspaceBackup([]string{"old", "other"}, connectionTestPassword, false); err != nil || got.PresetCount != 1 {
		t.Fatal(got, err)
	}
	ciphertext, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := connectionbackup.Open(ciphertext, connectionTestPassword)
	if err != nil || data.Version != 6 || !slices.Equal(data.Presets[0].Members, []int{1, 0}) {
		t.Fatal("portable archive must use row positions", err)
	}
	// One member already exists locally, with a different name and identity.
	dest, engine := importService(t)
	dest.profiles = []Profile{{ID: "existing", Name: "已有连接", URL: "https://two.example.test/", Drive: "V:"}}
	dest.chooseConnectionImport = func() (string, error) { return file, nil }
	preview, err := dest.PreviewConnectionImport(connectionTestPassword)
	if err != nil || preview.PresetCount != 1 {
		t.Fatal(preview, err)
	}
	rows, err := dest.PreviewWorkspacePresetImport(preview.Token)
	if err != nil || rows[0].Status != "missing" {
		t.Fatal(rows, err)
	}
	if n, err := dest.ApplyConnectionImport(preview.Token, []int{0}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err = dest.ApplyConnectionImport(preview.Token, []int{0}); err == nil {
		t.Fatal("connection import should remain one-shot")
	}
	rows, err = dest.PreviewWorkspacePresetImport(preview.Token)
	if err != nil || rows[0].Status != "ready" {
		t.Fatal(rows, err)
	}
	engineCalls := len(engine.paths)
	if n, err := dest.RestoreWorkspacePresets(preview.Token, []int{0}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	presets, err := dest.MountPresets()
	if err != nil || len(presets) != 1 || !slices.Equal(presets[0].ConnectionIDs, []string{"existing", dest.profiles[1].ID}) ||
		len(engine.paths) != engineCalls || dest.profiles[1].AutoMount {
		t.Fatal("restore changed connections or did not resolve new identities", presets, err)
	}
	rows, err = dest.PreviewWorkspacePresetImport(preview.Token)
	if err != nil || rows[0].Status != "duplicate" {
		t.Fatal(rows, err)
	}
	if _, err = dest.RestoreWorkspacePresets(preview.Token, []int{0}); err == nil {
		t.Fatal("same name should not overwrite")
	}
}

func TestWorkspacePresetArchiveRejectsInvalidMembers(t *testing.T) {
	archive := backupFixture()
	archive.Version = 6
	for _, members := range [][]int{nil, {0, 0}, {2}, {-1}} {
		archive.Presets = []connectionbackup.Preset{{Name: "方案", Members: members}}
		if _, err := connectionbackup.Seal(archive, connectionTestPassword); err == nil {
			t.Fatal("accepted invalid preset membership", members)
		}
	}
}

func TestWorkspaceBackupPreservesConnectionExportWithDamagedPresetFile(t *testing.T) {
	s, _ := importService(t)
	s.profiles = []Profile{{ID: "one", Name: "网盘", URL: "https://one.example.test/", Drive: "W:"}}
	path := filepath.Join(s.dir, "mount-presets.enc")
	if err := os.WriteFile(path, []byte("damaged settings"), 0600); err != nil {
		t.Fatal(err)
	}
	s.chooseConnectionExport = func() (string, error) { return filepath.Join(s.dir, "workspace.wdmconnections"), nil }
	got, err := s.ExportWorkspaceBackup([]string{"one"}, connectionTestPassword, false)
	if err != nil || got.Count != 1 || got.PresetCount != 0 || got.PresetWarning == "" {
		t.Fatal(got, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "damaged settings" {
		t.Fatal("damaged original was overwritten", err)
	}
}

func TestWorkspacePresetRoundTripWithWinFsp(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	source := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two free drive letters required", err)
	}
	dir := t.TempDir()
	for _, name := range []string{"one", "two"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "资料.txt"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := startConnectionAcceptanceDAV(t, source.cmd.Path, dir)
	var ids []string
	for i, name := range []string{"one", "two"} {
		p, err := source.Save(Profile{Name: name, URL: endpoint + "/" + name + "/", Drive: drives[i]})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	if _, err := source.SaveMountPreset("", "test plan", ids); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "winfsp.wdmconnections")
	source.chooseConnectionExport = func() (string, error) { return file, nil }
	if _, err := source.ExportWorkspaceBackup(ids, connectionTestPassword, false); err != nil {
		t.Fatal(err)
	}
	target := migrationTestDesktop(t)
	target.chooseConnectionImport = func() (string, error) { return file, nil }
	preview, err := target.PreviewConnectionImport(connectionTestPassword)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := target.ApplyConnectionImport(preview.Token, []int{0, 1}); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if n, err := target.RestoreWorkspacePresets(preview.Token, []int{0}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	presets, err := target.MountPresets()
	if err != nil || len(presets) != 1 {
		t.Fatal(presets, err)
	}
	report, err := target.RunMountPreset(presets[0].ID, true)
	if err != nil || len(report.Items) != 2 {
		t.Fatal(report, err)
	}
	for _, item := range report.Items {
		data, err := os.ReadFile(item.Drive + `\资料.txt`)
		if err != nil || item.State != "success" || string(data) != item.Name || slices.Contains(ids, item.ID) {
			t.Fatal("restored plan read from wrong mount", item, string(data), err)
		}
	}
}

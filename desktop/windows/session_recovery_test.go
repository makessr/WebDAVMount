package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionRecoveryPreservesCorruptFileUntilDismissal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, sessionRecoveryFile)
	damaged := []byte("invalid encrypted mount journal")
	if err := os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	profile := Profile{ID: "fixture", Name: "private name", URL: "https://private.example", Password: "private password", Drive: "W:"}
	s := &DesktopService{sessionRecovery: loadSessionRecovery(dir, []Profile{profile})}
	_, status := s.sessionRecovery.previousEntries()
	if status.Warning == "" || status.Previous != 0 {
		t.Fatal(status)
	}
	s.sessionRecovery.update(profile, true)
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, damaged) {
		t.Fatal("corrupt input was overwritten", err)
	}
	if err := s.DismissPreviousMounts(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypt(data, true)
	if err != nil || string(plain) != `{"fixture":"W:"}` {
		t.Fatal("unexpected checkpoint data", err)
	}
	prior := loadSessionRecovery(dir, []Profile{profile})
	_, status = prior.previousEntries()
	if status.Warning != "" || status.Previous != 1 {
		t.Fatal(status)
	}
	profile.Drive = "X:"
	_, status = loadSessionRecovery(dir, []Profile{profile}).previousEntries()
	if status.Warning != "" || status.Previous != 0 {
		t.Fatal("changed letter should not be selected", status)
	}
	s.sessionRecovery.finish()
	rows, err := readSessionRecovery(path)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestPreviousSessionManualRestoreWinFsp(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	s := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two unused drive letters required", err)
	}
	const file = "上次挂载.txt"
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, file), []byte("restore prior mount"), 0600); err != nil {
		t.Fatal(err)
	}
	engine := s.cmd.Path
	endpoint := startConnectionAcceptanceDAV(t, engine, source)
	first, err := s.Save(Profile{Name: "本次需恢复", Drive: drives[0], URL: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Save(Profile{Name: "手动卸载", Drive: drives[1], URL: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	dir := s.dir
	s.sessionRecovery = loadSessionRecovery(dir, s.profiles)
	for _, p := range []Profile{first, second} {
		if err := s.Mount(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Unmount(second.ID); err != nil {
		t.Fatal(err)
	}
	// Close the fixture engine without finalizing the process-level journal.
	s.close()
	reopened, err := newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	reopened.sessionRecovery = loadSessionRecovery(dir, reopened.profiles)
	if got, err := reopened.Recover(); err != nil || len(got) != 0 {
		t.Fatal("legacy current-session recovery changed previous mounts", got, err)
	}
	plan, err := reopened.PreviewRecovery()
	if err != nil || plan.Session.Previous != 1 || len(plan.Items) != 1 ||
		plan.Items[0].ID != first.ID || !plan.Items[0].Previous || plan.Items[0].State != "ready" {
		t.Fatal(plan, err)
	}
	if err := reopened.ApplyRecovery([]string{first.ID}, false, plan.Revision); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(first.Drive+`\`, file))
	if err != nil || string(got) != "restore prior mount" {
		t.Fatal(string(got), err)
	}
	plan, err = reopened.PreviewRecovery()
	if err != nil || plan.Session.Previous != 0 || len(plan.Items) != 1 || plan.Items[0].Previous || plan.Items[0].State != "skipped" {
		t.Fatal(plan, err)
	}
	reopened.sessionRecovery.finish()
	journal := loadSessionRecovery(dir, reopened.profiles)
	if _, status := journal.previousEntries(); status.Previous != 0 || status.Warning != "" {
		t.Fatal("normal exit retained an offer", status)
	}
}

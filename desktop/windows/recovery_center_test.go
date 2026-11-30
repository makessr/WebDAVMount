package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecoveryCenterRestartsAndRestoresOnlySelectedWinFsp(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated mount acceptance")
	}
	service := migrationTestDesktop(t)
	foreign := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 4 {
		t.Fatal("four unused letters required", err)
	}
	const file = "恢复范围.txt"
	root := t.TempDir()
	save := func(s *DesktopService, endpoint, name, drive string) Profile {
		t.Helper()
		p, err := s.Save(Profile{Name: name, Drive: drive, URL: endpoint + "/" + name + "/"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, name := range []string{"blocked", "selected", "unselected", "foreign", "never"} {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, file), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := startConnectionAcceptanceDAV(t, service.cmd.Path, root)
	blocked := save(service, endpoint, "blocked", drives[0])
	selected := save(service, endpoint, "selected", drives[1])
	unselected := save(service, endpoint, "unselected", drives[2])
	never := save(service, endpoint, "never", drives[3])
	outside := save(foreign, endpoint, "foreign", drives[0])
	for _, p := range []Profile{blocked, selected, unselected} {
		if err := service.Mount(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	stopEngine := func() {
		t.Helper()
		if err := service.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-service.done:
		case <-time.After(5 * time.Second):
			t.Fatal("engine did not exit")
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			occupied, err := occupiedWindowsDrives()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(occupied, blocked.Drive) && !slices.Contains(occupied, selected.Drive) && !slices.Contains(occupied, unselected.Drive) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("fixture letters were not released")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	stopEngine()
	preview := func() RecoveryPreview {
		t.Helper()
		plan, err := service.PreviewRecovery()
		if err != nil || len(plan.Items) != 3 {
			t.Fatal(plan, err)
		}
		return plan
	}
	before := preview()
	if err := foreign.Mount(outside.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.ApplyRecovery([]string{selected.ID}, false, before.Revision); err == nil || !strings.Contains(err.Error(), "已变化") {
		t.Fatal("stale recovery was accepted", err)
	}
	plan := preview()
	if plan.Online || plan.Items[0].ID != blocked.ID || plan.Items[0].State != "blocked" {
		t.Fatal(plan)
	}
	for _, id := range []string{blocked.ID, never.ID} {
		if err := service.ApplyRecovery([]string{id}, false, plan.Revision); err == nil || service.engineOnline() {
			t.Fatal("ineligible connection started recovery", id, err)
		}
	}
	service.autoRecovery.retry.pending = true
	if err := service.ApplyRecovery(nil, true, plan.Revision); err != nil || !service.engineOnline() || service.autoRecovery.retry.pending {
		t.Fatal("engine-only recovery could not settle the pending automatic retry", err)
	}
	verify := func(p Profile) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(p.Drive+`\`, file))
		if err != nil || string(data) != p.Name {
			t.Fatal(p.Drive, string(data), err)
		}
	}
	absent := func(p Profile) {
		t.Helper()
		drives, err := occupiedWindowsDrives()
		if err != nil || slices.Contains(drives, p.Drive) {
			t.Fatal("unexpected drive", p.Drive, err)
		}
	}
	absent(selected)
	absent(unselected)
	verify(outside)
	plan = preview()
	if err := service.ApplyRecovery([]string{selected.ID}, false, plan.Revision); err != nil || service.recovery[selected.ID] != "已恢复挂载" || len(service.recovery) != 1 {
		t.Fatal(service.recovery, err)
	}
	verify(selected)
	verify(outside)
	absent(unselected)
	if err := foreign.Unmount(outside.ID); err != nil {
		t.Fatal(err)
	}
	plan = preview()
	if err := service.ApplyRecovery([]string{blocked.ID}, false, plan.Revision); err != nil {
		t.Fatal(err)
	}
	verify(blocked)
	verify(selected)
	absent(unselected)
	stopEngine()
	if plan = preview(); plan.Online {
		t.Fatal(plan)
	}
	if err := service.ApplyRecovery([]string{selected.ID}, false, plan.Revision); err != nil || !service.engineOnline() || service.recovery[selected.ID] != "已恢复挂载" {
		t.Fatal(service.recovery, err)
	}
	verify(selected)
	absent(blocked)
	absent(unselected)
}

package desktop

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func startConnectionAcceptanceDAV(t *testing.T, engine, root string, flags ...string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"serve", "webdav", root, "--addr", addr}, flags...)
	server := exec.Command(engine, args...)
	server.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Process.Kill(); server.Wait() })
	for i := 0; i < 100; i++ {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err == nil {
			conn.Close()
			return "http://" + addr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("fixture DAV did not start")
	return ""
}

func TestConnectionManagementRealMountCopyAndSelectedIsolation(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated connection management acceptance")
	}
	s := migrationTestDesktop(t)
	root := t.TempDir()
	payload := bytes.Repeat([]byte("manager-read-only-fixture\n"), 8192)
	if err := os.WriteFile(filepath.Join(root, "中文资料.txt"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	endpoint := startConnectionAcceptanceDAV(t, s.cmd.Path, root)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 3 {
		t.Fatal("three free letters required", err)
	}
	first, err := s.Save(Profile{Name: "管理测试原盘", URL: endpoint, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Save(Profile{Name: "范围外的网盘", URL: endpoint, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MoveConnectionsToGroup([]string{first.ID}, "资料"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDirectoryFavorite(first.ID, DirectoryFavorite{Name: "根目录", Path: ""}); err != nil {
		t.Fatal(err)
	}
	if err := s.Mount(first.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveConnectionNote(first.ID, "  工作归档  "); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(first.Drive + `\中文资料.txt`); err != nil || !bytes.Equal(data, payload) {
		t.Fatal("mount was disturbed by the note edit", err)
	}
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	assigned, ok := snapshot["occupiedDrives"].([]string)
	if !ok || !slices.Contains(assigned, first.Drive) || slices.Contains(assigned, other.Drive) {
		t.Fatal("Windows disk assignment did not distinguish mounted and configured-only letters")
	}
	foreign := migrationTestDesktop(t)
	external, err := foreign.Save(Profile{Name: "另一引擎测试盘", URL: endpoint, Drive: other.Drive})
	if err != nil {
		t.Fatal(err)
	}
	if err := foreign.Mount(external.ID); err != nil {
		t.Fatal(err)
	}
	externalChecks, err := s.CheckConnections([]string{other.ID})
	if err != nil || len(externalChecks) != 1 || externalChecks[0].Mount != "盘符被 Windows 占用" || externalChecks[0].State != "success" {
		t.Fatalf("external drive occupancy and remote access were not reported independently: %+v, %v", externalChecks, err)
	}
	if err := s.Mount(other.ID); err == nil || err.Error() != "盘符已被占用，请编辑连接并选择其他盘符" {
		t.Fatal("mount did not refuse an existing Windows assignment", err)
	}
	if err := foreign.Unmount(external.ID); err != nil {
		t.Fatal(err)
	}
	checks, err := s.CheckConnections([]string{other.ID, first.ID})
	if err != nil || len(checks) != 2 || checks[0].State != "success" || checks[0].Mount != "已挂载" ||
		checks[1].State != "success" || checks[1].Mount != "未挂载" {
		t.Fatal("real DAV check did not distinguish mounted and unmounted connections", checks, err)
	}
	copy, err := s.CopyConnection(first.ID, "管理测试副本", drives[2], false)
	if err != nil || copy.AutoMount || copy.Group != "资料" || copy.Note != "工作归档" {
		t.Fatal("copy while original mounted failed", copy, err)
	}
	if report, err := s.MountConnections([]string{copy.ID, other.ID}); err != nil || len(report.Items) != 2 || report.Items[0].ID != other.ID || report.Items[1].ID != copy.ID || report.Items[0].State != "success" || report.Items[1].State != "success" {
		t.Fatal("selected batch not in stored order", report, err)
	}
	for _, p := range []Profile{first, copy, other} {
		data, err := os.ReadFile(p.Drive + `\中文资料.txt`)
		if err != nil || !bytes.Equal(data, payload) {
			t.Fatal("mounted content differs", err)
		}
	}
	if result, err := s.SetConnectionsAutoMount([]string{first.ID, copy.ID}, true); err != nil || result.Changed != 2 {
		t.Fatal(result, err)
	}
	if report, err := s.UnmountConnections([]string{copy.ID}); err != nil || len(report.Items) != 1 || report.Items[0].State != "success" {
		t.Fatal(report, err)
	}
	if _, err := s.DeleteConnections([]string{first.ID, copy.ID}); err == nil || len(s.profiles) != 3 {
		t.Fatal("mounted selection partially deleted")
	}
	if _, err := s.UnmountConnections([]string{first.ID}); err != nil {
		t.Fatal(err)
	}
	result, err := s.DeleteConnections([]string{first.ID, copy.ID})
	if err != nil || result.Changed != 2 || result.Warning != "" || len(s.profiles) != 1 || s.profiles[0].ID != other.ID {
		t.Fatal("selected delete altered unrelated connection", result, err)
	}
	data, err := os.ReadFile(other.Drive + `\中文资料.txt`)
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatal("unrelated mount lost", err)
	}
	if err := os.WriteFile(other.Drive+`\禁止写入.txt`, []byte("reject"), 0600); err == nil {
		t.Fatal("mount accepted write")
	}
	data, err = os.ReadFile(filepath.Join(root, "中文资料.txt"))
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatal("source changed", err)
	}
	if _, err := os.Stat(filepath.Join(root, "禁止写入.txt")); !os.IsNotExist(err) {
		t.Fatal("write reached source", err)
	}
	s.close()
	for _, drive := range drives[:3] {
		if _, err := os.Stat(drive + `\`); !os.IsNotExist(err) {
			t.Fatal("owned drive not released", drive, err)
		}
	}
	report := map[string]any{"status": "PASS", "version": appVersion, "realLocalDAVAndWinFsp": true, "copyWhileSourceMounted": true, "selectedBatchOrderAndScope": true, "autoMountOnlyChangesNextLaunch": true, "mountedDeleteEntireBatchRefused": true, "unrelatedMountReadableAfterDelete": true, "sourceBytesUnchanged": true, "writeRefused": true, "ownedDrivesReleased": true, "realUserDataTouched": false}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("testdata/connection-manager-real-"+appVersion+".json", b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionRecoveryPreservesNewOwnerOfDriveLetter(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated connection management acceptance")
	}
	service := migrationTestDesktop(t)
	foreign := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("two unused drive letters required", err)
	}
	const filename = "盘符归属.txt"
	source := t.TempDir()
	for _, fixture := range []string{"original", "unaffected", "new-owner"} {
		root := filepath.Join(source, fixture)
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filename), []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := startConnectionAcceptanceDAV(t, service.cmd.Path, source)
	save := func(s *DesktopService, name, drive string) Profile {
		t.Helper()
		p, err := s.Save(Profile{Name: name, URL: endpoint + "/" + name + "/", Drive: drive})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	mount := func(s *DesktopService, p Profile) {
		t.Helper()
		if err := s.Mount(p.ID); err != nil {
			t.Fatalf("mount %s: %v", p.Name, err)
		}
	}
	verify := func(p Profile) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(p.Drive+`\`, filename))
		if err != nil || string(data) != p.Name {
			t.Fatalf("expected %s on %s, got %q (%v)", p.Name, p.Drive, data, err)
		}
	}
	original := save(service, "original", drives[0])
	unaffected := save(service, "unaffected", drives[1])
	newOwner := save(foreign, "new-owner", original.Drive)
	mount(service, original)
	mount(service, unaffected)
	verify(original)
	verify(unaffected)
	if err := service.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-service.done:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture engine did not exit")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		assigned, err := occupiedWindowsDrives()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(assigned, original.Drive) && !slices.Contains(assigned, unaffected.Drive) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture drive letters were not released")
		}
		time.Sleep(25 * time.Millisecond)
	}
	mount(foreign, newOwner)
	verify(newOwner)

	partial, err := service.Recover()
	if err != nil || !strings.HasPrefix(partial[original.ID], "恢复失败：盘符已被占用") ||
		partial[unaffected.ID] != "已恢复挂载" || recoverySucceeded(partial) {
		t.Fatalf("expected only the conflicting drive to fail recovery: %v (%v)", partial, err)
	}
	verify(newOwner)
	verify(unaffected)
	if err := foreign.Unmount(newOwner.ID); err != nil {
		t.Fatal(err)
	}
	completed, err := service.Recover()
	if err != nil || completed[original.ID] != "已恢复挂载" ||
		!strings.HasPrefix(completed[unaffected.ID], "盘符保持挂载") || !recoverySucceeded(completed) {
		t.Fatalf("expected the released drive to recover on retry: %v (%v)", completed, err)
	}
	verify(original)
	verify(unaffected)
	service.close()
	assigned, err := occupiedWindowsDrives()
	if err != nil || slices.Contains(assigned, original.Drive) || slices.Contains(assigned, unaffected.Drive) {
		t.Fatalf("test drive letters remained after shutdown: %v", err)
	}
	t.Log("partial recovery preserved the foreign mount; retry recovered only the released drive")
}

func TestConnectionDriveSwapWithWindowsOccupancy(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated connection management acceptance")
	}
	service := migrationTestDesktop(t)
	foreign := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 3 {
		t.Fatal("three free drive letters required", err)
	}
	root := t.TempDir()
	for _, folder := range []string{"one", "two", "external"} {
		dir := filepath.Join(root, folder)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "资料.txt"), []byte(folder), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := startConnectionAcceptanceDAV(t, service.cmd.Path, root)
	save := func(s *DesktopService, name, drive string) Profile {
		t.Helper()
		profile, err := s.Save(Profile{Name: name, URL: endpoint + "/" + name + "/", Drive: drive})
		if err != nil {
			t.Fatal(err)
		}
		return profile
	}
	mount := func(s *DesktopService, p Profile) {
		t.Helper()
		if err := s.Mount(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	one := save(service, "one", drives[0])
	two := save(service, "two", drives[1])
	untouched := save(service, "external", drives[2])
	external := save(foreign, "external", two.Drive)
	if err := service.SaveConnectionNote(one.ID, "盘符调整保留备注"); err != nil {
		t.Fatal(err)
	}
	ids := []string{one.ID, two.ID}
	plan, err := service.PreviewConnectionDrives(ids)
	if err != nil || len(plan.Rows) != 2 || !slices.Contains(plan.Available, one.Drive) ||
		!slices.Contains(plan.Available, two.Drive) || slices.Contains(plan.Available, untouched.Drive) {
		t.Fatal("incorrect preview", plan, err)
	}
	swap := []ConnectionDriveChange{{ID: one.ID, From: one.Drive, To: two.Drive}, {ID: two.ID, From: two.Drive, To: one.Drive}}
	mount(foreign, external)
	if _, err := service.SaveConnectionDrives(swap); err == nil || !strings.Contains(err.Error(), "目标盘符不可用") ||
		service.profiles[0].Drive != one.Drive || service.profiles[1].Drive != two.Drive {
		t.Fatal("stale preview conflict did not retain both profiles", err)
	}
	data, err := os.ReadFile(filepath.Join(two.Drive+`\`, "资料.txt"))
	if err != nil || string(data) != "external" {
		t.Fatal("foreign mount changed", err)
	}
	if err := foreign.Unmount(external.ID); err != nil {
		t.Fatal(err)
	}
	duplicate := []ConnectionDriveChange{swap[0], {ID: two.ID, From: two.Drive, To: two.Drive}}
	if _, err := service.SaveConnectionDrives(duplicate); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatal("duplicate target accepted", err)
	}
	result, err := service.SaveConnectionDrives(swap)
	if err != nil || result.Changed != 2 || service.profiles[0].Note != "盘符调整保留备注" ||
		service.profiles[0].ID != one.ID || service.profiles[1].ID != two.ID || service.profiles[2].Drive != untouched.Drive {
		t.Fatal("swap did not preserve identity, metadata and unrelated assignment", result, err)
	}
	if _, err := service.SaveConnectionDrives(swap); err == nil || !strings.Contains(err.Error(), "原盘符已变化") {
		t.Fatal("stale original letters accepted", err)
	}
	mount(service, one)
	mount(service, two)
	if _, err := service.PreviewConnectionDrives(ids); err == nil || !strings.Contains(err.Error(), "已挂载") {
		t.Fatal("mounted selection accepted", err)
	}
	for drive, want := range map[string]string{one.Drive: "two", two.Drive: "one"} {
		data, err := os.ReadFile(filepath.Join(drive+`\`, "资料.txt"))
		if err != nil || string(data) != want {
			t.Fatalf("expected %s on %s, got %q (%v)", want, drive, data, err)
		}
	}
	t.Log("blocked occupied, duplicate, stale and mounted changes; both WinFsp mounts read expected content after the swap")
}

package desktop

import (
	"bytes"
	"golang.org/x/sys/windows"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDesktopEngineLifecycle(t *testing.T) {
	engine, e := filepath.Abs("bin/rclone.exe")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(engine); e != nil {
		t.Skip("需要官方 rclone.exe")
	}
	fixture := t.TempDir()
	os.WriteFile(filepath.Join(fixture, "中文.txt"), []byte("字节验证"), 0600)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := ln.Addr().String()
	ln.Close()
	server := exec.Command(engine, "serve", "webdav", fixture, "--addr", addr, "--user", "fixture", "--pass", "test-secret")
	if e = server.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	for i := 0; i < 50; i++ {
		r, e := http.Get("http://" + addr)
		if e == nil {
			r.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	state := t.TempDir()
	s, e := newDesktop(state, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	if e = s.SaveCacheSettings(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 3}); e != nil {
		t.Fatal(e)
	}
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("没有空闲盘符")
	}
	p, e := s.Save(Profile{Name: "本机集成测试", URL: "http://" + addr, User: "fixture", Password: "test-secret", Drive: drive})
	if e != nil {
		t.Fatal(e)
	}
	if p.Password != "" {
		t.Fatal("返回了密码")
	}
	enc, e := os.ReadFile(filepath.Join(state, "profiles.enc"))
	if e != nil || bytes.Contains(enc, []byte("test-secret")) {
		t.Fatal("密码未加密")
	}
	listing, e := s.Browse(p.ID, "")
	if e != nil {
		t.Fatal(e)
	}
	if len(listing["list"].([]any)) != 1 {
		t.Fatal(listing)
	}
	if e = s.Mount(p.ID); e != nil {
		t.Fatal(e)
	}
	defer s.Unmount(p.ID)
	if e = s.SaveCacheSettings(CacheSettings{MaxGiB: 3}); e == nil {
		t.Fatal("挂载时允许修改缓存")
	}
	if e = s.ClearCache(); e == nil {
		t.Fatal("挂载时允许清理缓存")
	}
	if _, e = s.Save(p); e == nil {
		t.Fatal("允许编辑已挂载连接")
	}
	if e = s.Delete(p.ID); e == nil {
		t.Fatal("允许删除已挂载连接")
	}
	root, _ := windows.UTF16PtrFromString(drive + `\`)
	label := make([]uint16, 261)
	if e = windows.GetVolumeInformation(root, &label[0], uint32(len(label)), nil, nil, nil, nil, 0); e != nil {
		t.Fatal(e)
	}
	if got := windows.UTF16ToString(label); got != p.Name {
		t.Fatalf("卷标 = %q，期望连接名称 %q", got, p.Name)
	}
	data, e := os.ReadFile(drive + `\中文.txt`)
	if e != nil || string(data) != "字节验证" {
		t.Fatalf("读取: %s %v", data, e)
	}
	if _, e = os.Stat(filepath.Join(s.cacheRoot, "vfs")); e != nil {
		t.Fatal("挂载未使用自定义缓存", e)
	}
	if e = os.WriteFile(drive+`\blocked.txt`, []byte("blocked"), 0600); e == nil {
		t.Fatal("挂载允许写入")
	}
	secondDrive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, err := os.Stat(d + `\`); os.IsNotExist(err) {
			secondDrive = d
			break
		}
	}
	if secondDrive == "" {
		t.Fatal("没有第二个测试盘符")
	}
	second, err := s.Save(Profile{Name: "并行连接", URL: "http://" + addr, User: "fixture", Password: "test-secret", Drive: secondDrive})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Mount(second.ID); err != nil {
		t.Fatal(err)
	}
	if e = s.Unmount(p.ID); e != nil {
		debug, _ := s.call("mount/listmounts", nil)
		t.Logf("卸载失败时挂载列表: %#v", debug)
		t.Fatal(e)
	}
	if _, e = os.Stat(drive + `\`); e == nil {
		t.Fatal("盘符残留")
	}
	e = s.Mount(p.ID)
	if s.safeDriveReuse {
		if e != nil {
			t.Fatal("修复后的引擎应支持多盘时直接重挂", e)
		}
		data, e = os.ReadFile(secondDrive + `\中文.txt`)
		if e != nil || string(data) != "字节验证" {
			t.Fatal("重挂不应影响另一个盘", e)
		}
		if e = s.Unmount(p.ID); e != nil {
			t.Fatal(e)
		}
	} else if e == nil {
		t.Fatal("旧引擎在其他盘仍挂载时不应立即复用已卸载盘符")
	}
	if e = s.Unmount(second.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.Delete(second.ID); e != nil {
		t.Fatal(e)
	}
	p.Name = "修改后的中文名称"
	p, e = s.Save(p) // Blank password must retain the saved secret.
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Browse(p.ID, ""); e != nil {
		t.Fatal("编辑后未保留密码", e)
	}
	if e = s.Mount(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = windows.GetVolumeInformation(root, &label[0], uint32(len(label)), nil, nil, nil, nil, 0); e != nil {
		t.Fatal(e)
	}
	if windows.UTF16ToString(label) != p.Name {
		t.Fatal("编辑后卷标未更新")
	}
	if e = s.Unmount(p.ID); e != nil {
		t.Fatal(e)
	}
	// Restart another isolated engine against the DPAPI-encrypted state.
	restarted, e := newDesktop(state, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.close()
	if _, e = restarted.Browse(p.ID, ""); e != nil {
		t.Fatal("重启后凭据不可用", e)
	}
	snap, e := restarted.Snapshot()
	if e != nil {
		t.Fatal(e)
	}
	if snap["profiles"].([]Profile)[0].Password != "" {
		t.Fatal("快照泄漏密码")
	}
	p.ClearPassword = true
	p, e = restarted.Save(p)
	if e != nil {
		t.Fatal(e)
	}
	stored, e := restarted.find(p.ID)
	if e != nil || stored.Password != "" {
		t.Fatal("未清除密码")
	}
	p.Password = "test-secret"
	p, e = restarted.Save(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = restarted.Browse(p.ID, ""); e != nil {
		t.Fatal("更新密码失败", e)
	}
	if e = restarted.Delete(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(fixture, "中文.txt")); e != nil {
		t.Fatal("删除连接影响源文件")
	}
	final, e := newDesktop(state, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer final.close()
	if len(final.profiles) != 0 {
		t.Fatal("删除后重启连接仍在")
	}
}

func TestProfileValidation(t *testing.T) {
	for _, address := range []string{"http://example.com", "https://u:p@example.com", "https://example.com/?token=secret"} {
		if validate(Profile{Name: "test", URL: address, Drive: "W:"}) == nil {
			t.Fatal(address)
		}
	}
}

// Opt-in setup for testing the packaged GUI against an isolated localhost fixture.
func TestPrepareTrayFixture(t *testing.T) {
	dir := os.Getenv("WEBDAVMOUNT_GUI_FIXTURE")
	if dir == "" {
		t.Skip("GUI fixture setup not requested")
	}
	address := os.Getenv("WEBDAVMOUNT_GUI_URL")
	engine, _ := filepath.Abs("bin/rclone.exe")
	s, e := newDesktop(dir, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	if len(s.profiles) != 0 {
		t.Fatal("测试目录须为空")
	}
	name := os.Getenv("WEBDAVMOUNT_GUI_NAME")
	if name == "" {
		name = "托盘本机验证"
	}
	_, e = s.Save(Profile{Name: name, URL: address, Drive: os.Getenv("WEBDAVMOUNT_GUI_DRIVE"), AutoMount: os.Getenv("WEBDAVMOUNT_GUI_AUTOMOUNT") == "true"})
	if e != nil {
		t.Fatal(e)
	}
}

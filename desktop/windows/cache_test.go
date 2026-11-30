package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMissingCustomCacheFallsBackWithoutOverwritingSettings(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	configured := CacheSettings{BaseDir: filepath.Join(t.TempDir(), "removed-disk"), MaxGiB: 4}
	original, _ := json.Marshal(configured)
	path := filepath.Join(s.dir, "cache-settings.json")
	if e := os.WriteFile(path, original, 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.loadCacheSettings(); e != nil {
		t.Fatal(e)
	}
	if s.cacheSettings.BaseDir != "" || s.cacheSettings.MaxGiB != 4 || s.cacheWarning == "" {
		t.Fatal("未明确回退到默认位置")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(original) {
		t.Fatal("覆盖了原缓存设置")
	}
}

func TestCacheSettingsAndScopedCleanup(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, e := os.Stat(engine); e != nil {
		t.Skip("需要rclone")
	}
	state := t.TempDir()
	s, e := newDesktop(state, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	if s.cacheSettings.MaxGiB != 2 {
		t.Fatal("默认容量迁移错误")
	}
	parent := t.TempDir()
	keep := filepath.Join(parent, "用户文件.txt")
	os.WriteFile(keep, []byte("keep"), 0600)
	if e = s.SaveCacheSettings(CacheSettings{BaseDir: parent, MaxGiB: 3}); e != nil {
		t.Fatal(e)
	}
	if filepath.Dir(s.cacheRoot) != parent || s.cacheRoot == parent || s.cacheSettings.MaxGiB != 3 {
		t.Fatal(s.cacheRoot)
	}
	for _, name := range []string{"vfs", "vfsMeta"} {
		dir := filepath.Join(s.cacheRoot, name)
		os.MkdirAll(dir, 0700)
		os.WriteFile(filepath.Join(dir, "fixture"), []byte("cache"), 0600)
	}
	unknown := filepath.Join(s.cacheRoot, "保留.txt")
	os.WriteFile(unknown, []byte("keep"), 0600)
	info, e := s.CacheInfo()
	if e != nil || info.Files != 3 || info.LogicalBytes != 14 {
		t.Fatal(info, e)
	}
	if e = s.ClearCache(); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{keep, unknown} {
		if _, e = os.Stat(path); e != nil {
			t.Fatal("清理越界", path, e)
		}
	}
	if _, e = os.Stat(filepath.Join(s.cacheRoot, "vfs")); !os.IsNotExist(e) {
		t.Fatal("缓存未清理", e)
	}
	restarted, e := newDesktop(state, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.close()
	if restarted.cacheSettings.MaxGiB != 3 || restarted.cacheRoot != s.cacheRoot {
		t.Fatal("设置未持久化")
	}
	for _, bad := range []CacheSettings{{MaxGiB: 0}, {MaxGiB: 1025}, {BaseDir: "relative", MaxGiB: 2}, {BaseDir: filepath.Join(parent, "missing"), MaxGiB: 2}} {
		if e = s.SaveCacheSettings(bad); e == nil {
			t.Fatal("接受无效设置", bad)
		}
	}
	// Symlink creation may require developer mode; when available, refuse cleanup rather than traverse it.
	outside := t.TempDir()
	link := filepath.Join(s.cacheRoot, "vfs")
	if e = os.Symlink(outside, link); e == nil {
		if e = s.ClearCache(); e == nil {
			t.Fatal("允许清理包含符号链接的缓存")
		}
	}
}

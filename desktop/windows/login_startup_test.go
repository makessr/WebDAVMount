package desktop

import (
	"errors"
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeLoginStartup struct {
	value   string
	failure error
	writes  int
}

func (f *fakeLoginStartup) Read() (string, error) { return f.value, nil }
func (f *fakeLoginStartup) Write(value string) error {
	if f.failure != nil {
		return f.failure
	}
	f.value = value
	f.writes++
	return nil
}
func (f *fakeLoginStartup) Delete() error {
	if f.failure != nil {
		return f.failure
	}
	f.value = ""
	f.writes++
	return nil
}

func TestLoginStartupDefaultsUpdateAndFailure(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "客户端 空格.exe")
	if err := os.WriteFile(exe, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	store := &fakeLoginStartup{}
	c := &loginStartupController{executable: exe, available: true, store: store}
	info, err := c.Info()
	if err != nil || info.Enabled || store.writes != 0 {
		t.Fatal("默认读取不应启用", info, err)
	}
	store.value = `"C:\Old\WebDAVMount.exe"`
	info, err = c.Info()
	if err != nil || !info.Enabled || info.CurrentProgram || info.Warning == "" {
		t.Fatal("未识别旧路径", info, err)
	}
	info, err = c.Save(true)
	if err != nil || !info.Enabled || !info.CurrentProgram || store.value != `"`+exe+`"` {
		t.Fatal("未登记带空格路径", info, err)
	}
	old := store.value
	store.failure = errors.New("private-registry-detail")
	if _, err = c.Save(false); err == nil || store.value != old || strings.Contains(err.Error(), "private-registry-detail") {
		t.Fatal("失败处理不正确", err)
	}
	store.failure = nil
	info, err = c.Save(false)
	if err != nil || info.Enabled || store.value != "" {
		t.Fatal("关闭未移除登记", info, err)
	}
}

func TestLoginStartupIsolatedAndCommandValidation(t *testing.T) {
	store := &fakeLoginStartup{value: "untouched"}
	c := &loginStartupController{available: false, store: store}
	info, err := c.Info()
	if err != nil || info.Available || info.Enabled || info.Warning == "" {
		t.Fatal(info, err)
	}
	if _, err = c.Save(true); err == nil || store.writes != 0 || store.value != "untouched" {
		t.Fatal("独立实例修改了启动项")
	}
	for _, exe := range []string{"relative.exe", `C:\bad"path.exe`, "C:\\bad\npath.exe", `C:\` + strings.Repeat("界", 260) + ".exe", `C:\` + strings.Repeat("😀", 130) + ".exe"} {
		if _, err := loginStartupCommand(exe); err == nil {
			t.Fatalf("接受无效或超长命令 %q", exe)
		}
	}
}

func TestLoginStartupRegistryRoundTripInPrivateTestKey(t *testing.T) {
	// Never touches the real Run key. Proves that disabling deletes only our value.
	const prefix = `Software\WebDAVMount\Tests\LoginStartup-`
	path := prefix + randomID()
	if !strings.HasPrefix(path, prefix) {
		t.Fatal("test key escaped")
	}
	r := registryLoginStartup{key: path}
	value, err := r.Read()
	if err != nil || value != "" {
		t.Fatal(value, err)
	}
	if err = r.Delete(); err != nil {
		t.Fatal(err)
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE); err == nil {
		k.Close()
		t.Fatal("读取或关闭创建了注册表项")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		k.Close()
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	if err = k.SetStringValue("OtherApplication", "preserve"); err != nil {
		t.Fatal(err)
	}
	if err = r.Write(`"C:\Fixture Folder\WebDAVMount.exe"`); err != nil {
		t.Fatal(err)
	}
	value, err = r.Read()
	if err != nil || value != `"C:\Fixture Folder\WebDAVMount.exe"` {
		t.Fatal(value, err)
	}
	if err = r.Delete(); err != nil {
		t.Fatal(err)
	}
	value, err = r.Read()
	if err != nil || value != "" {
		t.Fatal(value, err)
	}
	other, _, err := k.GetStringValue("OtherApplication")
	if err != nil || other != "preserve" {
		t.Fatal("影响其他启动值", other, err)
	}
}

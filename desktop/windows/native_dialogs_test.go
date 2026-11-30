package desktop

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeDialogCancellationIsNotFailure(t *testing.T) {
	path, err := normalizeDialogResult("", errors.New("cancelled by user"))
	if path != "" || err != nil {
		t.Fatal("取消被当作失败", path, err)
	}
	failure := errors.New("dialog initialization failed")
	if _, err = normalizeDialogResult("", failure); err != failure {
		t.Fatal("吞掉了真实对话框错误")
	}
}

func TestDiagnosticViewerAndCustomExport(t *testing.T) {
	s := &DesktopService{}
	for i := 0; i < 300; i++ {
		s.recordDiagnostic("operations/list", errors.New("private-response"), time.Duration(i)*time.Millisecond)
	}
	report := s.Diagnostics()
	if len(report.Events) != 256 || report.Events[0].DurationMs != 44 {
		t.Fatal("日志窗口不正确")
	}
	report.Events[0].Result = "changed"
	if s.Diagnostics().Events[0].Result == "changed" {
		t.Fatal("查看日志更改了内部记录")
	}
	root := t.TempDir()
	path := filepath.Join(root, "自定义诊断")
	s.chooseDiagnosticFile = func() (string, error) { return path, nil }
	saved, err := s.ExportDiagnosticsAs()
	if err != nil || saved != path+".json" {
		t.Fatal(saved, err)
	}
	data, err := os.ReadFile(saved)
	if err != nil || bytes.Contains(data, []byte("private-response")) || !bytes.Contains(data, []byte("operation_failed")) {
		t.Fatal("自定义导出脱敏失败", err)
	}
	if _, err = s.ExportDiagnosticsAs(); err == nil {
		t.Fatal("允许无提示覆盖已有文件")
	}
	after, _ := os.ReadFile(saved)
	if !bytes.Equal(data, after) {
		t.Fatal("已有导出被改写")
	}
	s.chooseDiagnosticFile = func() (string, error) { return "", nil }
	if result, err := s.ExportDiagnosticsAs(); err != nil || result != "" {
		t.Fatal("取消导出应为空结果", result, err)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatal("取消创建了文件")
	}
}

func TestCacheFolderSelectionDoesNotApplySettings(t *testing.T) {
	root := t.TempDir()
	s := &DesktopService{dir: t.TempDir(), cacheSettings: CacheSettings{MaxGiB: 2}}
	s.chooseCacheDirectory = func(current string) (string, error) { return root, nil }
	selected, err := s.ChooseCacheDirectory("")
	if err != nil || selected != root {
		t.Fatal(selected, err)
	}
	if s.cacheSettings.BaseDir != "" || s.cacheRoot != "" {
		t.Fatal("选择目录即应用了设置")
	}
	if _, err := os.Stat(filepath.Join(s.dir, "cache-settings.json")); !os.IsNotExist(err) {
		t.Fatal("选择目录写入了配置")
	}
	s.chooseCacheDirectory = func(string) (string, error) { return "", nil }
	if selected, err = s.ChooseCacheDirectory(root); err != nil || selected != "" {
		t.Fatal("取消未保留表单选择", selected, err)
	}
	s.chooseCacheDirectory = func(string) (string, error) { return filepath.Join(root, "missing"), nil }
	if _, err = s.ChooseCacheDirectory(""); err == nil {
		t.Fatal("接受不存在目录")
	}
}

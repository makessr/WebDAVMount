package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDependencyReportMissingComponents(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "rclone.exe")
	missing := func() (string, error) { return "", errors.New("测试组件缺失") }
	report := checkDependenciesWith(absent, missing, missing)
	if report.Ready || len(report.Components) != 3 {
		t.Fatal(report)
	}
	text := report.problemText()
	for _, expected := range []string{"rclone", "WinFsp", "WebView2", "完整解压"} {
		if !strings.Contains(text, expected) {
			t.Fatal(text)
		}
	}
}
func TestDependenciesWithRealBundledRclone(t *testing.T) {
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, e := os.Stat(engine); e != nil {
		t.Skip("需要随包引擎")
	}
	good := func() (string, error) { return "test-version", nil }
	report := checkDependenciesWith(engine, good, good)
	if !report.Ready || !strings.HasPrefix(report.Components[0].Version, "rclone v") {
		t.Fatal(report)
	}
}

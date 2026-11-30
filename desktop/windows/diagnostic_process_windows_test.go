package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDiagnosticProcessHelper(t *testing.T) {
	dir := os.Getenv("WEBDAVMOUNT_DIAG_CHILD_DIR")
	phase := os.Getenv("WEBDAVMOUNT_DIAG_CHILD_PHASE")
	if dir == "" {
		t.Skip("isolated process fixture only")
	}
	marker, e := os.ReadFile(filepath.Join(dir, "fixture-marker"))
	if e != nil || string(marker) != "isolated-diagnostic-process-v1" {
		t.Fatal("fixture not owned")
	}
	s := &DesktopService{dir: dir}
	if phase == "record" {
		for i := 0; i < 5; i++ {
			s.recordDiagnostic("operations/list", errors.New("synthetic-private-raw-error"), time.Millisecond)
		}
		os.Exit(91)
	}
	if phase != "verify" {
		t.Fatal("invalid fixture phase")
	}
	report := s.DiagnosticSessions()
	if len(report.Sessions) != 2 || len(report.Sessions[1].Events) != 5 || len(report.Sessions[0].Events) != 0 {
		t.Fatal(report)
	}
	s.chooseDiagnosticFile = func() (string, error) { return filepath.Join(dir, "previous-export.json"), nil }
	if _, e = s.ExportDiagnosticSessionAs(report.Sessions[1].ID); e != nil {
		t.Fatal(e)
	}
	data, e := json.Marshal(report)
	if e != nil {
		t.Fatal(e)
	}
	if e = atomicWriteSettings(filepath.Join(dir, "verified.json"), data); e != nil {
		t.Fatal(e)
	}
}

func TestDiagnosticIndependentProcessRestartPreservesEvidence(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "fixture-marker"), []byte("isolated-diagnostic-process-v1"), 0600); e != nil {
		t.Fatal(e)
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	for _, phase := range []string{"record", "verify"} {
		cmd := exec.Command(exe, "-test.run=^TestDiagnosticProcessHelper$", "-test.count=1", "-test.timeout=30s")
		cmd.Env = append(os.Environ(), "WEBDAVMOUNT_DIAG_CHILD_DIR="+dir, "WEBDAVMOUNT_DIAG_CHILD_PHASE="+phase)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		output, e := cmd.CombinedOutput()
		if phase == "record" {
			if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != 91 {
				t.Fatal("fixture did not exit abruptly", e, string(output))
			}
		} else if e != nil {
			t.Fatal(e, string(output))
		}
	}
	for _, name := range []string{"diagnostics.json", "previous-export.json", "verified.json"} {
		data, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil || bytes.Contains(data, []byte("synthetic-private-raw-error")) {
			t.Fatal("missing evidence or raw error leak", name, e)
		}
	}
}

package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func diagnosticTestTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[rel] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDiagnosticExportRefusalsPreserveFiles(t *testing.T) {
	for _, scenario := range []string{"no-picker", "picker-error", "cancel", "relative", "missing-parent", "existing-file", "existing-directory"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			keep := filepath.Join(root, "keep.json")
			if err := os.WriteFile(keep, []byte("existing user file"), 0600); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "existing-directory")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			s := &DesktopService{dir: root}
			s.recordDiagnostic("operations/list", errors.New("synthetic-private-error"), time.Millisecond)
			path := ""
			switch scenario {
			case "picker-error":
				s.chooseDiagnosticFile = func() (string, error) { return "", errors.New("synthetic-private-picker-error") }
			case "cancel":
				s.chooseDiagnosticFile = func() (string, error) { return "", nil }
			case "relative":
				path = "relative.json"
			case "missing-parent":
				path = filepath.Join(root, "missing", "export.json")
			case "existing-file":
				path = keep
			case "existing-directory":
				path = dir + ".json"
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if path != "" {
				s.chooseDiagnosticFile = func() (string, error) { return path, nil }
			}
			before := diagnosticTestTree(t, root)
			result, err := s.ExportDiagnosticsAs()
			if result != "" {
				t.Fatal("refusal/cancel returned a saved path")
			}
			if scenario == "cancel" {
				if err != nil {
					t.Fatal("cancel became failure", err)
				}
			} else if err == nil {
				t.Fatal("invalid export accepted")
			}
			if err != nil && bytes.Contains([]byte(err.Error()), []byte("synthetic-private")) {
				t.Fatal("raw picker error exposed")
			}
			if !reflect.DeepEqual(before, diagnosticTestTree(t, root)) {
				t.Fatal("failed/cancelled export changed files")
			}
			if len(s.Diagnostics().Events) != 1 {
				t.Fatal("export failure changed session events")
			}
		})
	}
}

func validateDiagnosticExport(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if len(raw) != 4 {
		return errors.New("unexpected top-level fields")
	}
	for _, key := range []string{"version", "os", "arch", "events"} {
		if _, ok := raw[key]; !ok {
			return errors.New("missing metadata field")
		}
	}
	var events []map[string]json.RawMessage
	if err := json.Unmarshal(raw["events"], &events); err != nil {
		return err
	}
	if len(events) > 256 {
		return errors.New("unbounded event count")
	}
	for _, event := range events {
		if len(event) != 4 {
			return errors.New("unexpected event fields")
		}
		for _, key := range []string{"time", "operation", "result", "durationMs"} {
			if _, ok := event[key]; !ok {
				return errors.New("missing event field")
			}
		}
		var op, result, stamp string
		if err := json.Unmarshal(event["operation"], &op); err != nil {
			return err
		}
		if !diagnosticOperations[op] {
			return errors.New("unapproved operation exposed")
		}
		if err := json.Unmarshal(event["result"], &result); err != nil {
			return err
		}
		switch result {
		case "success", "cancelled", "operation_failed", "authentication_or_permission", "rate_limited", "tls_certificate", "timeout", "engine_unavailable", "network_unavailable":
		default:
			return errors.New("raw/unapproved result exposed")
		}
		if err := json.Unmarshal(event["time"], &stamp); err != nil {
			return err
		}
		if _, err := time.Parse(time.RFC3339, stamp); err != nil {
			return err
		}
	}
	return nil
}

func TestDiagnosticExportAllowlistExcludesSensitiveInputs(t *testing.T) {
	s := &DesktopService{dir: t.TempDir(), profiles: []Profile{{ID: "synthetic-private-profile", Name: "synthetic-private-name", User: "synthetic-private-account", Password: "synthetic-private-password", URL: "https://synthetic-private.example/dav"}}}
	for op := range diagnosticOperations {
		for _, message := range []string{"synthetic-private-password", "密码 synthetic-private-password", "证书 synthetic-private-certificate", "超时 synthetic-private-url", "连接网盘 synthetic-private-account"} {
			s.recordDiagnostic(op, errors.New(message), time.Millisecond)
		}
	}
	count := len(s.Diagnostics().Events)
	s.recordDiagnostic("synthetic-private-operation", errors.New("synthetic-private-error"), time.Millisecond)
	if len(s.Diagnostics().Events) != count {
		t.Fatal("unknown operation recorded")
	}
	custom := filepath.Join(t.TempDir(), "export.json")
	s.chooseDiagnosticFile = func() (string, error) { return custom, nil }
	for _, export := range []func() (string, error){s.ExportDiagnostics, s.ExportDiagnosticsAs} {
		path, err := export()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("synthetic-private")) {
			t.Fatal("sensitive synthetic input in export")
		}
		if err := validateDiagnosticExport(data); err != nil {
			t.Fatal(err)
		}
	}
	persisted, err := os.ReadFile(filepath.Join(s.dir, "diagnostics.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(persisted, []byte("synthetic-private")) {
		t.Fatal("sensitive synthetic input in local log")
	}
}

func TestDiagnosticConcurrentRecordingAndExport(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	var wg sync.WaitGroup
	for writer := 0; writer < 4; writer++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				s.recordDiagnostic("operations/list", errors.New("synthetic-private-concurrent-error"), time.Millisecond)
			}
		}()
	}
	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				path, err := s.ExportDiagnostics()
				if err != nil {
					t.Error(err)
					return
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Error(err)
					return
				}
				if err := validateDiagnosticExport(data); err != nil {
					t.Error(err)
					return
				}
				if bytes.Contains(data, []byte("synthetic-private")) {
					t.Error("raw input in concurrent export")
					return
				}
			}
		}()
	}
	wg.Wait()
	if len(s.Diagnostics().Events) != 256 {
		t.Fatal("session ring not bounded to latest 256")
	}
	paths, err := filepath.Glob(filepath.Join(s.dir, "diagnostic-exports", "*.json"))
	if err != nil || len(paths) != 40 {
		t.Fatal("concurrent exports collided or missing", err)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "diagnostics.json"))
	if err != nil {
		t.Fatal(err)
	}
	var archive diagnosticArchive
	if err = json.Unmarshal(data, &archive); err != nil || len(archive.Sessions) != 1 || len(archive.Sessions[0].Events) != 256 {
		t.Fatal("persisted log incomplete", err)
	}
}

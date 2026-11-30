package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticHistorySurvivesFreshService(t *testing.T) {
	dir := t.TempDir()
	first := &DesktopService{dir: dir}
	first.recordDiagnostic("operations/list", nil, time.Millisecond)
	// A new process/service has no in-memory events. Previously the disk log
	// was never loaded, so restarting made all prior evidence unavailable.
	second := &DesktopService{dir: dir}
	data, e := os.ReadFile(filepath.Join(dir, "diagnostics.json"))
	if e != nil {
		t.Fatal(e)
	}
	if len(data) == 0 {
		t.Fatal("missing persisted evidence")
	}
	if len(second.Diagnostics().Events) != 0 {
		t.Fatal("current session must start empty")
	}
	report := second.DiagnosticSessions()
	if len(report.Sessions) != 2 || len(report.Sessions[1].Events) != 1 || report.Sessions[0].ID == report.Sessions[1].ID {
		t.Fatal("prior evidence lost", report)
	}
	second.recordDiagnostic("mount/mount", nil, time.Millisecond)
	third := (&DesktopService{dir: dir}).DiagnosticSessions()
	if len(third.Sessions) != 3 || third.Sessions[1].Events[0].Operation != "mount/mount" || third.Sessions[2].Events[0].Operation != "operations/list" {
		t.Fatal(third)
	}
}

func TestDiagnosticDiskFailureKeepsMemoryAndRecoversLater(t *testing.T) {
	dir := t.TempDir()
	s := &DesktopService{dir: dir}
	s.recordDiagnostic("operations/list", nil, time.Millisecond)
	file := filepath.Join(dir, "diagnostics.json")
	if e := os.Remove(file); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(file, 0700); e != nil {
		t.Fatal(e)
	}
	marker := filepath.Join(file, "keep")
	os.WriteFile(marker, []byte("do not touch"), 0600)
	s.recordDiagnostic("mount/mount", nil, time.Millisecond)
	r := s.DiagnosticSessions()
	if r.Warning == "" || len(r.Sessions[0].Events) != 2 {
		t.Fatal(r)
	}
	if b, e := os.ReadFile(marker); e != nil || string(b) != "do not touch" {
		t.Fatal("failed save changed old target", e)
	}
	if e := os.Remove(marker); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(file); e != nil {
		t.Fatal(e)
	}
	s.recordDiagnostic("mount/unmount", nil, time.Millisecond)
	if r = s.DiagnosticSessions(); r.Warning != "" || len(r.Sessions[0].Events) != 3 {
		t.Fatal("persistence did not recover", r)
	}
}

func TestDiagnosticLegacyUpgradeAndSessionExport(t *testing.T) {
	dir := t.TempDir()
	legacy := []DiagnosticEvent{{Time: time.Now().UTC().Format(time.RFC3339), Operation: "mount/mount", Result: "timeout", DurationMs: 15}}
	b, _ := json.Marshal(legacy)
	os.WriteFile(filepath.Join(dir, "diagnostics.json"), b, 0600)
	s := &DesktopService{dir: dir}
	r := s.DiagnosticSessions()
	if len(r.Sessions) != 2 || r.Sessions[1].Version != "legacy" {
		t.Fatal(r)
	}
	file := filepath.Join(t.TempDir(), "prior.json")
	s.chooseDiagnosticFile = func() (string, error) { return file, nil }
	if p, e := s.ExportDiagnosticSessionAs(r.Sessions[1].ID); e != nil || p != file {
		t.Fatal(p, e)
	}
	data, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	var export struct {
		Events         []DiagnosticEvent `json:"events"`
		SessionVersion string            `json:"sessionVersion"`
	}
	if json.Unmarshal(data, &export) != nil || len(export.Events) != 1 || export.SessionVersion != "legacy" {
		t.Fatal(string(data))
	}
	called := false
	s.chooseDiagnosticFile = func() (string, error) { called = true; return "", nil }
	if _, e = s.ExportDiagnosticSessionAs("not-a-session"); e == nil || called {
		t.Fatal("unknown session reached picker")
	}
	s.recordDiagnostic("operations/list", nil, time.Millisecond)
	persisted, _ := os.ReadFile(filepath.Join(dir, "diagnostics.json"))
	var archive diagnosticArchive
	if json.Unmarshal(persisted, &archive) != nil || archive.Format != 1 || len(archive.Sessions) != 2 {
		t.Fatal("legacy format not safely upgraded")
	}
}

func TestDiagnosticUntrustedHistoryPreservedAndNotExported(t *testing.T) {
	for _, content := range []string{`[{"time":"secret","operation":"secret","result":"success","durationMs":1}]`, `{"format":1,"sessions":[],"password":"synthetic-secret"}`, strings.Repeat("x", diagnosticArchiveLimit+1)} {
		t.Run(fmt.Sprint(len(content)), func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "diagnostics.json")
			os.WriteFile(file, []byte(content), 0600)
			s := &DesktopService{dir: dir}
			r := s.DiagnosticSessions()
			if r.Warning == "" || len(r.Sessions) != 1 {
				t.Fatal(r)
			}
			s.recordDiagnostic("operations/list", errors.New("synthetic-private-error"), time.Millisecond)
			after, _ := os.ReadFile(file)
			if !bytes.Equal(after, []byte(content)) {
				t.Fatal("untrusted history overwritten")
			}
			r = s.DiagnosticSessions()
			safe, _ := json.Marshal(r)
			if bytes.Contains(safe, []byte("synthetic-private-error")) || bytes.Contains(safe, []byte("synthetic-secret")) || len(r.Sessions[0].Events) != 1 {
				t.Fatal("raw history/error escaped allowlist")
			}
		})
	}
}

func TestDiagnosticRetentionCopiesAndOldTempHardLink(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 8; i++ {
		s := &DesktopService{dir: dir}
		s.recordDiagnostic("operations/list", nil, time.Millisecond)
	}
	s := &DesktopService{dir: dir}
	r := s.DiagnosticSessions()
	if len(r.Sessions) != 5 {
		t.Fatal("history not bounded", len(r.Sessions))
	}
	r.Sessions[1].Events[0].Operation = "synthetic-mutation"
	if s.DiagnosticSessions().Sessions[1].Events[0].Operation == "synthetic-mutation" {
		t.Fatal("API result aliases live history")
	}
	sentinel := filepath.Join(dir, "keep.txt")
	os.WriteFile(sentinel, []byte("untouched"), 0600)
	if e := os.Link(sentinel, filepath.Join(dir, "diagnostics.json.tmp")); e != nil {
		t.Skip("hard links unavailable", e)
	}
	s.recordDiagnostic("mount/mount", nil, time.Millisecond)
	b, e := os.ReadFile(sentinel)
	if e != nil || string(b) != "untouched" {
		t.Fatal("legacy fixed temp was followed", e)
	}
}

func TestDiagnosticEngineRestartKeepsCurrentSession(t *testing.T) {
	s := migrationTestDesktop(t)
	s.recordDiagnostic("operations/list", nil, time.Millisecond)
	id := s.DiagnosticSessions().CurrentID
	if e := s.restartCacheEngine(); e != nil {
		t.Fatal(e)
	}
	report := s.DiagnosticSessions()
	if report.CurrentID != id || len(report.Sessions) != 1 {
		t.Fatal("engine replacement split session", report)
	}
	found := false
	for _, event := range report.Sessions[0].Events {
		if event.Operation == "operations/list" {
			found = true
		}
	}
	if !found {
		t.Fatal("earlier engine events lost")
	}
}

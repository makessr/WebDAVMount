package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestDiagnosticArchiveReaderDuringDeleteAccess(t *testing.T) {
	dir := t.TempDir()
	s := &DesktopService{dir: dir}
	s.recordDiagnostic("operations/list", nil, time.Millisecond)
	path := filepath.Join(dir, "diagnostics.json")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	disk := newDiagnosticStore(dir)
	if disk.blocked || len(disk.history) != 1 || len(disk.history[0].Events) != 1 {
		t.Fatal("archive reader must coexist with the atomic publisher", disk.loadPhase, disk.loadError)
	}
}

func TestDiagnosticConcurrentWritersSnapshotsAndExports(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_DIAGNOSTIC_STRESS") != "1" {
		t.Skip("opt-in disk-backed concurrency investigation; see docs/日志并发压力核对.md")
	}
	dir := t.TempDir()
	previous := &DesktopService{dir: dir}
	previous.recordDiagnostic("operations/list", nil, time.Millisecond)
	s := &DesktopService{dir: dir}
	s.recordDiagnostic("startup.retry", nil, 9999*time.Millisecond)
	id := s.DiagnosticSessions().CurrentID
	// Internal engine replacement shares this store. Exercise both service
	// wrappers concurrently, with no real engines or user profiles involved.
	replacement := &DesktopService{dir: dir, diagnosticLog: s.sessionLog()}
	exportDir := t.TempDir()
	var exportNumber atomic.Int32
	s.chooseDiagnosticFile = func() (string, error) {
		return filepath.Join(exportDir, fmt.Sprintf("session-%03d.json", exportNumber.Add(1))), nil
	}
	const writers, writes, readers, scans = 8, 24, 4, 25
	start := make(chan struct{})
	var wg sync.WaitGroup
	for writer := 0; writer < writers; writer++ {
		wg.Add(1)
		go func(writer int) {
			defer wg.Done()
			<-start
			target := s
			if writer%2 == 0 {
				target = replacement
			}
			for n := 0; n < writes; n++ {
				operation := []string{"startup.retry", "recovery.auto", "operations/list"}[n%3]
				target.recordDiagnostic(operation, errors.New("synthetic-private-error"), time.Duration(writer*writes+n+1)*time.Millisecond)
			}
		}(writer)
	}
	for reader := 0; reader < readers; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for n := 0; n < scans; n++ {
				report := s.DiagnosticSessions()
				if report.CurrentID != id || len(report.Sessions) != 2 {
					t.Error("session identity/history changed during concurrent reads")
					return
				}
				for _, session := range report.Sessions {
					if !validDiagnosticEvents(session.Events) {
						t.Error("partial or invalid event snapshot")
						return
					}
				}
				// Returned current and historical slices must never alias the
				// store, even while another wrapper appends and persists events.
				report.Sessions[0].Events[0].Operation = "synthetic-mutation"
				report.Sessions[1].Events[0].Operation = "synthetic-mutation"
				if n%5 == 0 {
					if _, err := s.ExportDiagnosticSessionAs(id); err != nil {
						t.Error("concurrent export failed", err)
						return
					}
					// Read the actual on-disk archive through a fresh reader,
					// while writes replace it. No partial JSON is acceptable.
					disk := newDiagnosticStore(dir)
					if disk.blocked || disk.warning != "" || len(disk.history) != 2 {
						probe, readErr := os.ReadFile(filepath.Join(dir, "diagnostics.json"))
						t.Errorf("concurrent disk reader: phase=%q cause=%v blocked=%v warning=%q history=%d probeRead=%v probeJSON=%v pathCheck=%v", disk.loadPhase, disk.loadError, disk.blocked, disk.warning, len(disk.history), readErr, json.Valid(probe), noReparse(filepath.Join(dir, "diagnostics.json")))
						return
					}
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	report := s.DiagnosticSessions()
	if report.Warning != "" || report.CurrentID != id || len(report.Sessions[0].Events) != writers*writes+1 {
		t.Fatal("concurrent writes lost events or failed to persist", report.Warning, len(report.Sessions[0].Events), s.sessionLog().writeError)
	}
	seen := map[int64]bool{}
	for _, event := range report.Sessions[0].Events {
		if seen[event.DurationMs] || !validDiagnosticEvents([]DiagnosticEvent{event}) {
			t.Fatal("duplicate or altered event", event)
		}
		seen[event.DurationMs] = true
	}
	for n := int64(1); n <= writers*writes; n++ {
		if !seen[n] {
			t.Fatal("concurrent event missing", n)
		}
	}
	if !seen[9999] {
		t.Fatal("initial event lost")
	}
	for n := int32(1); n <= exportNumber.Load(); n++ {
		data, err := os.ReadFile(filepath.Join(exportDir, fmt.Sprintf("session-%03d.json", n)))
		if err != nil {
			t.Fatal(err)
		}
		var exported struct {
			DiagnosticReport
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(data, &exported) != nil || exported.SessionID != id || len(exported.Events) == 0 || !validDiagnosticEvents(exported.Events) {
			t.Fatal("partial or invalid concurrent export")
		}
	}
	if exportNumber.Load() != readers*5 {
		t.Fatal("missing export", exportNumber.Load())
	}
	restarted := (&DesktopService{dir: dir}).DiagnosticSessions()
	if restarted.Warning != "" || len(restarted.Sessions) != 3 || restarted.Sessions[1].ID != id || len(restarted.Sessions[1].Events) != writers*writes+1 {
		t.Fatal("persisted concurrent records lost on restart")
	}
	t.Logf("PASS: %d writers, %d current events, %d snapshots, %d exports and %d concurrent disk reads; all persisted events survived fresh service", writers, writers*writes+1, readers*scans, exportNumber.Load(), readers*5)
}

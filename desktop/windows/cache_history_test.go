package desktop

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func historyTestState(t *testing.T) *DesktopService {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "cache")
	os.MkdirAll(root, 0700)
	os.WriteFile(filepath.Join(root, "保留.txt"), []byte("must remain"), 0600)
	return &DesktopService{dir: dir, cacheRoot: root}
}

func TestCacheHistoryEncryptedPersistenceDedupAndForgetDoesNotDelete(t *testing.T) {
	s := historyTestState(t)
	if report := s.CacheHistory(); len(report.Entries) != 0 || report.Warning != "" {
		t.Fatal(report)
	}
	file := filepath.Join(s.dir, "cache-history.enc")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("listing created history")
	}
	if err := s.RememberCacheDirectory(s.cacheRoot); err != nil {
		t.Fatal(err)
	}
	report := s.CacheHistory()
	if len(report.Entries) != 1 || !report.Entries[0].Current {
		t.Fatal(report)
	}
	id := report.Entries[0].ID
	data, _ := os.ReadFile(file)
	if bytes.Contains(data, []byte(s.cacheRoot)) || bytes.Contains(data, []byte("manual")) {
		t.Fatal("history path stored in plaintext")
	}
	if err := s.recordCacheHistory(strings.ToUpper(s.cacheRoot), "changed"); err != nil {
		t.Fatal(err)
	}
	report = s.CacheHistory()
	if len(report.Entries) != 1 || report.Entries[0].ID != id || report.Entries[0].Kind != "changed" {
		t.Fatal(report)
	}
	reloaded := &DesktopService{dir: s.dir, cacheRoot: s.cacheRoot}
	if len(reloaded.CacheHistory().Entries) != 1 {
		t.Fatal("history not reloaded")
	}
	usage, err := s.CacheHistoryUsage(id)
	if err != nil || usage.Files != 1 || usage.LogicalBytes != 11 || usage.AllocatedBytes == nil {
		t.Fatal(usage, err)
	}
	if err = s.ForgetCacheHistory(id); err != nil {
		t.Fatal(err)
	}
	if len(s.CacheHistory().Entries) != 0 {
		t.Fatal("forget did not remove metadata")
	}
	if data, err = os.ReadFile(filepath.Join(s.cacheRoot, "保留.txt")); err != nil || string(data) != "must remain" {
		t.Fatal("forget deleted/changed cache data", err)
	}
}

func TestCacheHistoryRestrictsDirectoriesAndOpenErrorsAreSanitized(t *testing.T) {
	s := historyTestState(t)
	if err := s.RememberCacheDirectory(t.TempDir()); err == nil {
		t.Fatal("registered arbitrary directory")
	}
	if err := s.RememberCacheDirectory("cache"); err == nil {
		t.Fatal("relative path accepted")
	}
	if err := s.RememberCacheDirectory(s.cacheRoot); err != nil {
		t.Fatal(err)
	}
	id := s.CacheHistory().Entries[0].ID
	_, finish, busyErr := s.beginOperation("busy")
	if busyErr != nil {
		t.Fatal(busyErr)
	}
	if _, err := s.CacheHistoryUsage(id); err == nil {
		t.Fatal("history scan overlapped another operation")
	}
	finish()
	opened := ""
	s.openDirectory = func(path string) error { opened = path; return nil }
	if err := s.OpenCacheHistory("unknown"); err == nil || opened != "" {
		t.Fatal("unknown record opened")
	}
	if err := s.OpenCacheHistory(id); err != nil || !strings.EqualFold(opened, s.cacheRoot) {
		t.Fatal(opened, err)
	}
	s.openDirectory = func(string) error { return fmt.Errorf("private-location") }
	if err := s.OpenCacheHistory(id); err == nil || strings.Contains(err.Error(), "private-location") {
		t.Fatal(err)
	}
	// A missing directory stays recorded until the user explicitly forgets it.
	missing := filepath.Join(t.TempDir(), s.customCacheDirectoryName())
	if err := s.recordCacheHistory(missing, "manual"); err != nil {
		t.Fatal(err)
	}
	missingID := s.CacheHistory().Entries[0].ID
	if _, err := s.CacheHistoryUsage(missingID); err == nil {
		t.Fatal("missing directory scan succeeded")
	}
	if len(s.CacheHistory().Entries) != 2 {
		t.Fatal("missing record automatically discarded")
	}
}

func TestCacheHistoryCorruptionAndCapacityPreserveExistingRecords(t *testing.T) {
	s := historyTestState(t)
	file := filepath.Join(s.dir, "cache-history.enc")
	bad := []byte("corrupted private record")
	os.WriteFile(file, bad, 0600)
	if report := s.CacheHistory(); report.Warning == "" || len(report.Entries) != 0 {
		t.Fatal(report)
	}
	if err := s.RememberCacheDirectory(s.cacheRoot); err == nil {
		t.Fatal("overwrote corrupt history")
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(bad, after) {
		t.Fatal("corrupt record not preserved")
	}
	records := make([]CacheHistoryEntry, maxCacheHistory)
	for i := range records {
		records[i] = CacheHistoryEntry{ID: randomID(), Path: filepath.Join(s.dir, fmt.Sprintf("old-%d", i), s.customCacheDirectoryName()), Kind: "changed", RecordedAt: time.Now().UTC().Format(time.RFC3339)}
	}
	if err := s.writeCacheHistoryLocked(records); err != nil {
		t.Fatal(err)
	}
	if err := s.RememberCacheDirectory(s.cacheRoot); err == nil {
		t.Fatal("silently discarded oldest history")
	}
	if len(s.CacheHistory().Entries) != maxCacheHistory {
		t.Fatal("capacity changed old records")
	}
	if err := s.ForgetCacheHistory(records[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RememberCacheDirectory(s.cacheRoot); err != nil {
		t.Fatal(err)
	}
}

func TestCacheHistoryAutomaticTrackingAndNonfatalHistoryWriteFailure(t *testing.T) {
	s := migrationTestDesktop(t)
	old := s.cacheRoot
	if err := s.SaveCacheSettings(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 2}); err != nil {
		t.Fatal(err)
	}
	report := s.CacheHistory()
	if len(report.Entries) != 1 || report.Entries[0].Kind != "changed" || report.Entries[0].Path != old {
		t.Fatal(report)
	}
	source := s.cacheRoot
	result, err := s.MigrateCache(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 3})
	if err != nil || result.HistoryWarning != "" {
		t.Fatal(result, err)
	}
	report = s.CacheHistory()
	if len(report.Entries) != 2 || report.Entries[0].Kind != "migrated" || report.Entries[0].Path != source {
		t.Fatal(report)
	}
	// A history-write problem must not roll back a successful cache migration.
	os.WriteFile(filepath.Join(s.dir, "cache-history.enc"), []byte("broken"), 0600)
	result, err = s.MigrateCache(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 4})
	if err != nil || result.Phase != "done" || result.HistoryWarning == "" || !s.engineOnline() {
		t.Fatal(result, err)
	}
	if report = s.CacheHistory(); report.Warning == "" {
		t.Fatal("history corruption was hidden")
	}
}

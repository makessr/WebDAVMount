package desktop

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheCleanupOnlyVerifiedExpiredUnchangedMigration(t *testing.T) {
	for _, kind := range []string{"eligible", "disabled", "young", "changed", "manual", "incomplete", "active"} {
		t.Run(kind, func(t *testing.T) {
			s := historyTestState(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"mountPoints":[]}`)) }))
			t.Cleanup(server.Close)
			s.addr = server.URL
			s.client = server.Client()
			s.done = make(chan struct{})
			root := filepath.Join(t.TempDir(), s.customCacheDirectoryName())
			if e := os.MkdirAll(filepath.Join(root, "vfs"), 0700); e != nil {
				t.Fatal(e)
			}
			file := filepath.Join(root, "vfs", "fixture.bin")
			os.WriteFile(file, []byte("synthetic cache"), 0600)
			marker := filepath.Join(root, "keep.txt")
			os.WriteFile(marker, []byte("unrelated"), 0600)
			recordKind := "migrated"
			if kind == "manual" || kind == "incomplete" {
				recordKind = kind
			}
			if e := s.recordCacheHistory(root, recordKind); e != nil {
				t.Fatal(e)
			}
			entries, e := s.readCacheHistoryLocked()
			if e != nil {
				t.Fatal(e)
			}
			if recordKind == "migrated" && entries[0].CleanupIdentity == nil {
				t.Fatal("missing migration identity")
			}
			entries[0].RecordedAt = time.Now().Add(-31 * 24 * time.Hour).UTC().Format(time.RFC3339)
			if kind == "young" {
				entries[0].RecordedAt = time.Now().UTC().Format(time.RFC3339)
			}
			if e = s.writeCacheHistoryLocked(entries); e != nil {
				t.Fatal(e)
			}
			if kind == "changed" {
				os.WriteFile(filepath.Join(root, "vfs", "new.bin"), []byte("changed"), 0600)
			}
			if kind == "active" {
				s.cacheRoot = root
			}
			if kind != "disabled" {
				if e = s.SaveCacheCleanupPolicy(CacheCleanupPolicy{Enabled: true, RetainDays: 30}); e != nil {
					t.Fatal(e)
				}
			}
			report, e := s.RunRetainedCacheCleanup()
			if e != nil {
				t.Fatal(e)
			}
			_, e = os.Stat(file)
			if kind == "eligible" {
				if !os.IsNotExist(e) || len(report.Items) != 1 || report.Items[0].State != "cleaned" {
					t.Fatal(report, e)
				}
			} else if e != nil {
				t.Fatal("protected cache removed", kind, e)
			}
			if b, e := os.ReadFile(marker); e != nil || string(b) != "unrelated" {
				t.Fatal("unrelated file changed", e)
			}
			if len(s.CacheHistory().Entries) != 1 {
				t.Fatal("history removed")
			}
		})
	}
}

func TestCacheCleanupDefaultsAndInvalidPolicyFailClosed(t *testing.T) {
	s := historyTestState(t)
	if p := s.CacheCleanupInfo().Policy; p.Enabled || p.RetainDays != 30 {
		t.Fatal(p)
	}
	if e := s.SaveCacheCleanupPolicy(CacheCleanupPolicy{Enabled: true, RetainDays: 6}); e == nil {
		t.Fatal("unsafe retention accepted")
	}
	os.WriteFile(filepath.Join(s.dir, "cache-cleanup.json"), []byte(`{"enabled":true,"retainDays":0}`), 0600)
	if p := s.CacheCleanupInfo(); p.Policy.Enabled || p.Warning == "" {
		t.Fatal(p)
	}
	if _, e := s.RunRetainedCacheCleanup(); e == nil {
		t.Fatal("invalid policy accepted")
	}
}

func TestCacheCleanupSkippedEntriesDoNotStarveLaterCaches(t *testing.T) {
	s := historyTestState(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"mountPoints":[]}`)) }))
	defer server.Close()
	s.addr = server.URL
	s.client = server.Client()
	s.done = make(chan struct{})
	var eligible string
	for i := 0; i < 4; i++ {
		root := filepath.Join(t.TempDir(), s.customCacheDirectoryName())
		os.MkdirAll(filepath.Join(root, "vfs"), 0700)
		file := filepath.Join(root, "vfs", "fixture")
		os.WriteFile(file, []byte("old cache"), 0600)
		if e := s.recordCacheHistory(root, "migrated"); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			eligible = file
		} else {
			os.WriteFile(filepath.Join(root, "vfs", "changed"), []byte("changed"), 0600)
		}
	}
	entries, e := s.readCacheHistoryLocked()
	if e != nil {
		t.Fatal(e)
	}
	for i := range entries {
		entries[i].RecordedAt = time.Now().Add(-31 * 24 * time.Hour).UTC().Format(time.RFC3339)
	}
	if e = s.writeCacheHistoryLocked(entries); e != nil {
		t.Fatal(e)
	}
	if e = s.SaveCacheCleanupPolicy(CacheCleanupPolicy{Enabled: true, RetainDays: 30}); e != nil {
		t.Fatal(e)
	}
	first, e := s.RunRetainedCacheCleanup()
	if e != nil || len(first.Items) != 3 {
		t.Fatal(first, e)
	}
	if _, e = os.Stat(eligible); e != nil {
		t.Fatal("limit ignored", e)
	}
	second, e := s.RunRetainedCacheCleanup()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(eligible); !os.IsNotExist(e) {
		t.Fatal("eligible cache starved behind skipped entries", second, e)
	}
	entries, e = s.readCacheHistoryLocked()
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if filepath.Dir(eligible) == filepath.Join(entry.Path, "vfs") && entry.CleanupIdentity != nil {
			t.Fatal("completed cleanup remained eligible")
		}
	}
}

func TestCacheCleanupRealEngineAfterVerifiedMigration(t *testing.T) {
	s := migrationTestDesktop(t)
	old := s.cacheRoot
	file := filepath.Join(old, "vfs", "fixture.bin")
	os.MkdirAll(filepath.Dir(file), 0700)
	if e := os.WriteFile(file, []byte("synthetic retained cache"), 0600); e != nil {
		t.Fatal(e)
	}
	marker := filepath.Join(old, "keep.txt")
	os.WriteFile(marker, []byte("preserved"), 0600)
	result, e := s.MigrateCache(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 3})
	if e != nil || result.Phase != "done" {
		t.Fatal(result, e)
	}
	entries, e := s.readCacheHistoryLocked()
	if e != nil || len(entries) != 1 || entries[0].CleanupIdentity == nil {
		t.Fatal(entries, e)
	}
	entries[0].RecordedAt = time.Now().Add(-31 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if e = s.writeCacheHistoryLocked(entries); e != nil {
		t.Fatal(e)
	}
	if e = s.SaveCacheCleanupPolicy(CacheCleanupPolicy{Enabled: true, RetainDays: 30}); e != nil {
		t.Fatal(e)
	}
	report, e := s.RunRetainedCacheCleanup()
	if e != nil || len(report.Items) != 1 || report.Items[0].State != "cleaned" {
		t.Fatal(report, e)
	}
	if _, e = os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("old cache retained", e)
	}
	if b, e := os.ReadFile(filepath.Join(s.cacheRoot, "vfs", "fixture.bin")); e != nil || string(b) != "synthetic retained cache" {
		t.Fatal("active cache changed", e)
	}
	if b, e := os.ReadFile(marker); e != nil || string(b) != "preserved" {
		t.Fatal("unrelated file changed", e)
	}
	if !s.engineOnline() {
		t.Fatal("cleanup stopped active engine")
	}
}

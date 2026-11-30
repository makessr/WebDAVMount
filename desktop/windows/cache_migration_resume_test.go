package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Seed exactly the on-disk boundary after one verified file publication and
// before the second file finishes. The process-kill acceptance covers the real
// writer; these fixtures make individual recovery hazards deterministic.
func seedMigrationResume(t *testing.T, s *DesktopService) *migrationJournal {
	t.Helper()
	for _, name := range []string{"first.bin", "second.bin"} {
		p := filepath.Join(s.cacheRoot, "vfs", name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(strings.Repeat(name, 8192)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := CacheSettings{BaseDir: t.TempDir(), MaxGiB: 3}
	preview, leases, err := s.migrationPaths(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, f := range leases {
			f.Close()
		}
	}()
	plan, err := planCacheMigration(context.Background(), preview.Source)
	if err != nil {
		t.Fatal(err)
	}
	stage, err := os.MkdirTemp(filepath.Dir(preview.Target), ".WebDAVMount-migration-")
	if err != nil {
		t.Fatal(err)
	}
	_, lease, err := migrationCanonicalDirectory(stage)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	sourceID, _ := migrationFileIdentity(leases[0])
	stageID, _ := migrationFileIdentity(lease)
	j := &migrationJournal{Version: 1, Created: time.Now().UTC(), Source: preview.Source, Target: preview.Target, Stage: stage, Config: config, SourceID: sourceID, StageID: stageID, Plan: plan}
	for _, dir := range plan.Directories {
		if err = os.MkdirAll(filepath.Join(stage, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	e := plan.Files[0]
	target := filepath.Join(stage, e.Path)
	if err = copyMigrationFile(context.Background(), filepath.Join(preview.Source, e.Path), target, e, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if err = verifyMigrationFile(context.Background(), filepath.Join(preview.Source, e.Path), target, e, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if err = s.writeMigrationJournal(j); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestCacheMigrationResumeAfterServiceRestart(t *testing.T) {
	s := migrationTestDesktop(t)
	j := seedMigrationResume(t, s)
	if err := os.WriteFile(filepath.Join(j.Stage, migrationScratchName), []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.ClearCache() == nil || s.SaveCacheSettings(CacheSettings{MaxGiB: 2}) == nil {
		t.Fatal("pending source was mutable by cache commands")
	}
	if _, err := s.MigrateCache(j.Config); err == nil {
		t.Fatal("pending migration replaced")
	}
	s.close()
	next, err := newDesktop(s.dir, s.cmd.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()
	if !next.PendingCacheMigration().Available {
		t.Fatal("pending task not visible after restart")
	}
	reviews := filepath.Join(j.Source, collectionJournalDirectory)
	if err := os.Mkdir(reviews, 0700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(reviews, "incomplete.json")
	if err := os.WriteFile(record, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := next.ResumeCacheMigration(); err == nil || !strings.Contains(err.Error(), "有目录操作待确认") {
		t.Fatalf("resume accepted an incomplete directory review record: %v", err)
	}
	if next.cacheRoot != j.Source || !next.PendingCacheMigration().Available {
		t.Fatal("blocked resume changed the source or discarded the migration")
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	status, err := next.ResumeCacheMigration()
	if err != nil || status.Phase != "done" || status.ReusedFiles != 1 || status.ReusedBytes != j.Plan.Files[0].Size || next.cacheRoot != j.Target {
		t.Fatal(status, err)
	}
	if next.PendingCacheMigration().Available {
		t.Fatal("completed journal retained")
	}
	if _, err = os.Stat(filepath.Join(j.Target, migrationScratchName)); !os.IsNotExist(err) {
		t.Fatal("partial file published")
	}
	for _, e := range j.Plan.Files {
		if err = verifyMigrationFile(context.Background(), filepath.Join(j.Source, e.Path), filepath.Join(j.Target, e.Path), e, func(int64) {}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCacheStartupKeepsOriginalWhenPublishedMigrationCannotBeConfirmed(t *testing.T) {
	for _, scenario := range []string{"missing", "replacement", "missing original"} {
		t.Run(scenario, func(t *testing.T) {
			s := migrationTestDesktop(t)
			j := seedMigrationResume(t, s)
			j.Ready = true
			if err := s.writeMigrationJournal(j); err != nil {
				t.Fatal(err)
			}
			if err := s.writeCacheSettings(j.Config); err != nil {
				t.Fatal(err)
			}
			settingsPath := filepath.Join(s.dir, "cache-settings.json")
			settingsBefore, err := os.ReadFile(settingsPath)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "replacement" {
				if err := os.Mkdir(j.Target, 0700); err != nil {
					t.Fatal(err)
				}
			}
			s.close()
			if scenario == "missing original" {
				if err := os.Rename(j.Source, j.Source+"-unavailable"); err != nil {
					t.Fatal(err)
				}
			}
			startup := &DesktopService{dir: s.dir}
			if err := startup.loadCacheSettings(); scenario == "missing original" {
				if err == nil || startup.cacheRoot != "" {
					t.Fatal("startup accepted an unverified directory")
				}
			} else if err != nil || startup.cacheRoot != j.Source || startup.cacheWarning == "" {
				t.Fatal("startup did not return to the original cache", err)
			}
			if scenario != "replacement" {
				if _, err := os.Lstat(j.Target); !os.IsNotExist(err) {
					t.Fatal("startup materialized an unverified target", err)
				}
			} else if entries, err := os.ReadDir(j.Target); err != nil || len(entries) != 0 {
				t.Fatal("startup changed the replacement target", err)
			}
			if data, err := os.ReadFile(settingsPath); err != nil || string(data) != string(settingsBefore) {
				t.Fatal("startup changed migration settings", err)
			}
			if journal, err := startup.readMigrationJournal(); err != nil || journal == nil || !journal.Ready {
				t.Fatal("startup lost the recovery journal", err)
			}
			if scenario != "missing original" {
				if err := startup.DiscardCacheMigration(); err != nil {
					t.Fatal(err)
				}
				reopened := &DesktopService{dir: s.dir}
				if err := reopened.loadCacheSettings(); err != nil || reopened.cacheRoot != j.Source || reopened.cacheWarning != "" {
					t.Fatal("discard reverted the cache selection", err)
				}
			}
		})
	}
}

func TestCacheStartupDoesNotCreateMissingDefaultMigrationTarget(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	custom := CacheSettings{BaseDir: t.TempDir(), MaxGiB: 2}
	source, err := s.prepareCache(custom)
	if err != nil {
		t.Fatal(err)
	}
	_, lease, err := migrationCanonicalDirectory(source)
	if err != nil {
		t.Fatal(err)
	}
	sourceID, err := migrationFileIdentity(lease)
	lease.Close()
	if err != nil {
		t.Fatal(err)
	}
	config := CacheSettings{MaxGiB: 3}
	target, err := s.cachePath(config)
	if err != nil {
		t.Fatal(err)
	}
	j := &migrationJournal{
		Version: 1, Created: time.Now().UTC(), Source: source, SourceID: sourceID,
		Target: target, Stage: filepath.Join(s.dir, ".WebDAVMount-migration-missing"), Config: config, Ready: true,
	}
	if err := s.writeMigrationJournal(j); err != nil {
		t.Fatal(err)
	}
	if err := s.writeCacheSettings(config); err != nil {
		t.Fatal(err)
	}
	if err := s.loadCacheSettings(); err != nil {
		t.Fatal(err)
	}
	if s.cacheRoot != source || s.cacheSettings.BaseDir != custom.BaseDir || s.cacheWarning == "" {
		t.Fatal("original custom cache was not used during recovery")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("startup created the unconfirmed default cache", err)
	}
}

func TestCacheMigrationResumeRejectsChangedContentAndIdentity(t *testing.T) {
	for _, kind := range []string{"source", "copy", "identity", "unknown", "traversal", "journal"} {
		t.Run(kind, func(t *testing.T) {
			s := migrationTestDesktop(t)
			j := seedMigrationResume(t, s)
			original := s.cacheRoot
			switch kind {
			case "source":
				os.WriteFile(filepath.Join(j.Source, j.Plan.Files[1].Path), []byte("changed"), 0600)
			case "copy":
				os.WriteFile(filepath.Join(j.Stage, j.Plan.Files[0].Path), []byte("corrupt"), 0600)
			case "identity":
				if err := os.Rename(j.Stage, j.Stage+"-retained"); err != nil {
					t.Fatal(err)
				}
				os.Mkdir(j.Stage, 0700)
			case "unknown":
				os.WriteFile(filepath.Join(j.Stage, "keep.txt"), []byte("unknown"), 0600)
			case "traversal":
				j.Plan.Files[0].Path = `vfs\..\escape`
				if err := s.writeMigrationJournal(j); err != nil {
					t.Fatal(err)
				}
			case "journal":
				os.WriteFile(filepath.Join(s.dir, migrationJournalName), []byte("broken"), 0600)
			}
			if _, err := s.ResumeCacheMigration(); err == nil {
				t.Fatal("unsafe recovery accepted")
			}
			if s.cacheRoot != original || !s.engineOnline() || !s.PendingCacheMigration().Available {
				t.Fatal("rejection lost original or task")
			}
			if err := s.DiscardCacheMigration(); err != nil {
				t.Fatal(err)
			}
			if s.PendingCacheMigration().Available {
				t.Fatal("discard retained journal")
			}
			if _, err := os.Stat(j.Stage); err != nil {
				t.Fatal("discard deleted copy", err)
			}
		})
	}
}

func TestCacheMigrationResumeAfterPublicationBeforeSettings(t *testing.T) {
	for _, saved := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-settings", true: "after-settings-restart"}[saved], func(t *testing.T) {
			s := migrationTestDesktop(t)
			j := seedMigrationResume(t, s)
			for _, e := range j.Plan.Files[1:] {
				target := filepath.Join(j.Stage, e.Path)
				if err := copyMigrationFile(context.Background(), filepath.Join(j.Source, e.Path), target, e, func(int64) {}); err != nil {
					t.Fatal(err)
				}
			}
			j.Ready = true
			if err := s.writeMigrationJournal(j); err != nil {
				t.Fatal(err)
			}
			if err := migrationPublishFile(j.Stage, j.Target); err != nil {
				t.Fatal(err)
			}
			if saved {
				if err := s.writeCacheSettings(j.Config); err != nil {
					t.Fatal(err)
				}
				s.close()
				next, err := newDesktop(s.dir, s.cmd.Path)
				if err != nil {
					t.Fatal(err)
				}
				defer next.close()
				s = next
			}
			status, err := s.ResumeCacheMigration()
			if err != nil || status.Phase != "done" || status.ReusedFiles != 2 || s.cacheRoot != j.Target {
				t.Fatal(status, err)
			}
		})
	}
}

func TestMigrationRejectsHardLinkedFiles(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "original")
	alias := filepath.Join(root, "linked")
	if err := os.WriteFile(source, []byte("keep original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(source, alias); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	entry := migrationEntry{Size: info.Size(), Modified: info.ModTime()}
	target := filepath.Join(root, "copy")
	if err = copyMigrationFile(context.Background(), source, target, entry, func(int64) {}); err == nil {
		t.Fatal("hard-linked source accepted")
	}
	if _, err = os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("unexpected destination")
	}
	data, err := os.ReadFile(alias)
	if err != nil || string(data) != "keep original" {
		t.Fatal("original changed", err)
	}
}

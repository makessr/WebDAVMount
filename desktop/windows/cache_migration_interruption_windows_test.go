package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMigrationInterruptedProcessHelper(t *testing.T) {
	root := os.Getenv("WEBDAVMOUNT_MIGRATION_CHILD_ROOT")
	phase := os.Getenv("WEBDAVMOUNT_MIGRATION_CHILD_PHASE")
	commitPhase := phase == "ready" || phase == "published" || phase == "settings" || phase == "engine" || phase == "history" || phase == "finished"
	if root == "" || (phase != "copying" && phase != "verifying" && !commitPhase) {
		t.Skip("isolated migration subprocess helper")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		t.Fatal(err)
	}
	if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		t.Fatal(err)
	}
	engine, _ := filepath.Abs("bin/rclone.exe")
	s, err := newDesktop(filepath.Join(root, "state"), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if commitPhase {
		s.migrationCommitHook = func(at string) {
			if at == phase {
				data, _ := json.Marshal(CacheMigrationStatus{Phase: phase})
				if e := os.WriteFile(filepath.Join(root, "observed.json"), data, 0600); e != nil {
					panic(e)
				}
				select {}
			}
		}
	}
	done := make(chan error, 1)
	go func() {
		_, e := s.MigrateCache(CacheSettings{BaseDir: filepath.Join(root, "target"), MaxGiB: 3})
		done <- e
	}()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		status := s.CacheMigrationStatus()
		if status.Phase == phase && (phase != "copying" || status.Files > 0) {
			data, e := json.Marshal(status)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(root, "observed.json"), data, 0600); e != nil {
				t.Fatal(e)
			}
			// Keep this test process alive for the parent even if migration
			// completes between observation and termination.
			time.Sleep(20 * time.Second)
			t.Fatal("parent did not terminate migration helper")
		}
		select {
		case e := <-done:
			t.Fatalf("migration completed before requested phase observation: %v", e)
		default:
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("migration phase observation timed out")
}

func migrationInterruptionHashes(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	hashes := map[string][32]byte{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		hashes[rel] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hashes
}

func interruptMigrationProcess(t *testing.T, root, phase string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestMigrationInterruptedProcessHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "WEBDAVMOUNT_MIGRATION_CHILD_ROOT="+root, "WEBDAVMOUNT_MIGRATION_CHILD_PHASE="+phase)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	active := true
	defer func() {
		if active {
			cmd.Process.Kill()
			<-done
		}
	}()
	var observed CacheMigrationStatus
	deadline := time.Now().Add(15 * time.Second)
	for {
		data, e := os.ReadFile(filepath.Join(root, "observed.json"))
		if e == nil && json.Unmarshal(data, &observed) == nil && observed.Phase == phase {
			break
		}
		select {
		case e := <-done:
			active = false
			t.Fatalf("migration helper exited before observation: %v", e)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("observation timed out")
		}
		time.Sleep(time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-done
	active = false
}

func TestCacheMigrationProcessInterruptionAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MIGRATION_INTERRUPTION") != "1" {
		t.Skip("opt-in migration interruption acceptance")
	}
	engine, _ := filepath.Abs("bin/rclone.exe")
	var records []map[string]any
	for _, phase := range []string{"copying", "verifying", "ready", "published", "settings", "engine", "history", "finished"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			state := filepath.Join(root, "state")
			source := filepath.Join(state, "cache")
			for _, dir := range []string{filepath.Join(source, "vfs", "隔离数据"), filepath.Join(source, "vfsMeta"), filepath.Join(root, "target")} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 128; i++ {
				data := []byte(strings.Repeat(fmt.Sprintf("fixture-%03d-", i), 8192))
				if err := os.WriteFile(filepath.Join(source, "vfs", "隔离数据", fmt.Sprintf("%03d.bin", i)), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(source, "vfsMeta", "synthetic.json"), []byte("synthetic metadata, not a real VFS index"), 0600); err != nil {
				t.Fatal(err)
			}
			baseline := migrationInterruptionHashes(t, source)
			seed := &DesktopService{dir: state}
			if err := seed.writeCacheSettings(CacheSettings{MaxGiB: 2}); err != nil {
				t.Fatal(err)
			}
			if err := seed.persist([]Profile{}); err != nil {
				t.Fatal(err)
			}
			profileBefore, err := os.ReadFile(filepath.Join(state, "profiles.enc"))
			if err != nil {
				t.Fatal(err)
			}
			interruptMigrationProcess(t, root, phase)
			if !reflect.DeepEqual(baseline, migrationInterruptionHashes(t, source)) {
				t.Fatal("original synthetic cache changed")
			}
			data, err := os.ReadFile(filepath.Join(state, "cache-settings.json"))
			if err != nil {
				t.Fatal(err)
			}
			var config CacheSettings
			if err = json.Unmarshal(data, &config); err != nil {
				t.Fatal("settings incomplete", err)
			}
			selected := "original"
			if config.BaseDir != "" {
				if config.BaseDir != filepath.Join(root, "target") || config.MaxGiB != 3 {
					t.Fatal("unexpected cache configuration")
				}
				selected = "new"
			} else if config.MaxGiB != 2 {
				t.Fatal("original capacity changed")
			}
			restarted, err := newDesktop(state, engine)
			if err != nil {
				t.Fatal("restart failed", err)
			}
			defer restarted.close()
			if !restarted.engineOnline() || !reflect.DeepEqual(baseline, migrationInterruptionHashes(t, restarted.cacheRoot)) {
				t.Fatal("restart selected incomplete cache")
			}
			if selected == "original" && !strings.EqualFold(restarted.cacheRoot, source) {
				t.Fatal("original cache was not selected")
			}
			profileAfter, err := os.ReadFile(filepath.Join(state, "profiles.enc"))
			if err != nil || sha256.Sum256(profileAfter) != sha256.Sum256(profileBefore) {
				t.Fatal("connection file changed", err)
			}
			if phase == "finished" {
				if restarted.PendingCacheMigration().Available || len(restarted.CacheHistory().Entries) != 1 {
					t.Fatal("completed migration lost history or retained journal")
				}
				records = append(records, map[string]any{"observedPhase": phase, "selectedAfterRestart": selected, "originalUnchanged": true, "profileUnchanged": true, "completedHistoryDurable": true})
				return
			}
			if !restarted.PendingCacheMigration().Available {
				t.Fatal("restart lost pending task")
			}
			result, err := restarted.ResumeCacheMigration()
			if err != nil || result.Phase != "done" {
				t.Fatal("new migration after restart failed", result, err)
			}
			if result.ReusedFiles < 1 || restarted.PendingCacheMigration().Available {
				t.Fatal("resume did not reuse completed files or clear journal", result)
			}
			if !reflect.DeepEqual(baseline, migrationInterruptionHashes(t, restarted.cacheRoot)) || !reflect.DeepEqual(baseline, migrationInterruptionHashes(t, source)) {
				t.Fatal("retry cache/source mismatch")
			}
			records = append(records, map[string]any{"observedPhase": phase, "selectedAfterRestart": selected, "files": len(baseline), "originalUnchanged": true, "profileUnchanged": true, "engineReady": true, "retryVerified": true, "resumedSameTask": true, "reusedFiles": result.ReusedFiles, "reusedBytes": result.ReusedBytes})
		})
	}
	if t.Failed() {
		return
	}
	report := map[string]any{"status": "PASS", "testedImplementation": appVersion, "cases": records, "realUserDataTouched": false, "scope": "Synthetic cache with real migration functions in isolated Job-contained test subprocesses. Phase observation and termination are separate. Includes ready-journal, directory publish, settings publish, engine adoption, history commit and journal removal. Not physical power loss, real VFS cached-file readability or hardware durability."}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", fmt.Sprintf("migration-interruption-%d.json", time.Now().UnixNano()))
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("report:", path)
}

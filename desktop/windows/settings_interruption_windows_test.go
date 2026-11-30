package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// This helper executes the real saving functions without an engine or UI.
// The parent owns its temporary directory and forcibly ends only this process.
func TestSettingsInterruptedWriterHelper(t *testing.T) {
	dir := os.Getenv("WEBDAVMOUNT_SETTINGS_CHILD_DIR")
	kind := os.Getenv("WEBDAVMOUNT_SETTINGS_CHILD_KIND")
	if dir == "" || (kind != "profiles" && kind != "cache") {
		t.Skip("isolated subprocess helper")
	}
	s := &DesktopService{dir: dir}
	signalled := false
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		if kind == "profiles" {
			err = s.persist([]Profile{{ID: "candidate", Name: "中断保存验证", User: strings.Repeat("x", 128<<10)}})
		} else {
			err = s.writeCacheSettings(CacheSettings{MaxGiB: 3})
		}
		if err != nil {
			t.Fatal(err)
		}
		if !signalled {
			if err := os.WriteFile(filepath.Join(dir, "published-once"), []byte("published"), 0600); err != nil {
				t.Fatal(err)
			}
			signalled = true
		}
	}
	t.Fatal("parent did not stop isolated writer within deadline")
}

func TestSettingsProcessInterruptionAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_SETTINGS_INTERRUPTION") != "1" {
		t.Skip("opt-in interrupted settings process acceptance")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var results []map[string]any
	for _, kind := range []string{"profiles", "cache"} {
		for cycle := 0; cycle < 8; cycle++ {
			t.Run(fmt.Sprintf("%s-%d", kind, cycle+1), func(t *testing.T) {
				dir := t.TempDir()
				s := &DesktopService{dir: dir}
				name := "profiles.enc"
				if kind == "profiles" {
					err = s.persist([]Profile{{ID: "baseline", Name: "原配置"}})
				} else {
					name = "cache-settings.json"
					err = s.writeCacheSettings(CacheSettings{MaxGiB: 2})
				}
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(exe, "-test.run=^TestSettingsInterruptedWriterHelper$", "-test.count=1")
				cmd.Env = append(os.Environ(), "WEBDAVMOUNT_SETTINGS_CHILD_DIR="+dir, "WEBDAVMOUNT_SETTINGS_CHILD_KIND="+kind)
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
				deadline := time.Now().Add(10 * time.Second)
				for {
					staging, e := filepath.Glob(filepath.Join(dir, ".settings-*.tmp"))
					if e != nil {
						t.Fatal(e)
					}
					_, publishedErr := os.Stat(filepath.Join(dir, "published-once"))
					if len(staging) > 0 && (cycle%2 == 0 || publishedErr == nil) {
						break
					}
					select {
					case e := <-done:
						active = false
						t.Fatalf("writer exited before staging observation: %v", e)
					default:
					}
					if time.Now().After(deadline) {
						t.Fatal("no staging file observed")
					}
					time.Sleep(time.Millisecond)
				}
				// Observation and termination are separate events. The writer may
				// publish in between; both old and new complete values are valid.
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				<-done
				active = false
				data, e := os.ReadFile(filepath.Join(dir, name))
				if e != nil {
					t.Fatal(e)
				}
				published := ""
				if kind == "profiles" {
					plain, e := crypt(data, true)
					if e != nil {
						t.Fatal("published profile cannot decrypt", e)
					}
					var profiles []Profile
					if e = json.Unmarshal(plain, &profiles); e != nil || len(profiles) != 1 {
						t.Fatal("published profile incomplete", e)
					}
					p := profiles[0]
					switch {
					case p.ID == "baseline" && p.Name == "原配置" && p.User == "":
						published = "old"
					case p.ID == "candidate" && p.Name == "中断保存验证" && p.User == strings.Repeat("x", 128<<10):
						published = "new"
					default:
						t.Fatal("unexpected profile payload")
					}
				} else {
					var config CacheSettings
					if e = json.Unmarshal(data, &config); e != nil || config.BaseDir != "" || (config.MaxGiB != 2 && config.MaxGiB != 3) {
						t.Fatal("published cache settings incomplete", e)
					}
					published = "old"
					if config.MaxGiB == 3 {
						published = "new"
					}
				}
				if cycle%2 != 0 && published != "new" {
					t.Fatal("already published settings regressed after termination")
				}
				staging, e := filepath.Glob(filepath.Join(dir, ".settings-*.tmp"))
				if e != nil {
					t.Fatal(e)
				}
				priorHashes := make(map[string][32]byte)
				for _, path := range staging {
					b, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					priorHashes[path] = sha256.Sum256(b)
				}
				// Actual leftover files from the killed writer must not prevent a
				// later save. They are deliberately not auto-deleted by the retry.
				if kind == "profiles" {
					e = s.persist([]Profile{{ID: "retry", Name: "重新保存"}})
				} else {
					e = s.writeCacheSettings(CacheSettings{MaxGiB: 4})
				}
				if e != nil {
					t.Fatal("save after process interruption failed", e)
				}
				for _, path := range staging {
					b, e := os.ReadFile(path)
					if e != nil || sha256.Sum256(b) != priorHashes[path] {
						t.Fatal("retry changed prior crash artifact", e)
					}
				}
				afterStaging, e := filepath.Glob(filepath.Join(dir, ".settings-*.tmp"))
				if e != nil || len(afterStaging) != len(staging) {
					t.Fatal("retry left new temporary files", e)
				}
				data, e = os.ReadFile(filepath.Join(dir, name))
				if e != nil {
					t.Fatal(e)
				}
				if kind == "profiles" {
					plain, e := crypt(data, true)
					if e != nil {
						t.Fatal(e)
					}
					var p []Profile
					if e = json.Unmarshal(plain, &p); e != nil || len(p) != 1 || p[0].ID != "retry" {
						t.Fatal("retry profile mismatch", e)
					}
				} else {
					var c CacheSettings
					if e = json.Unmarshal(data, &c); e != nil || c.MaxGiB != 4 {
						t.Fatal("retry cache settings mismatch", e)
					}
				}
				results = append(results, map[string]any{"kind": kind, "cycle": cycle + 1, "waitedForFirstPublish": cycle%2 != 0, "stagingObservedBeforeTermination": true, "published": published, "retainedStagingFiles": len(staging), "retainedStagingBytesUnchanged": true, "retrySucceeded": true})
			})
		}
	}
	if t.Failed() {
		return
	}
	report := map[string]any{"status": "PASS", "testedImplementation": "0.23.1", "cycles": results, "count": len(results), "scope": "Isolated test subprocess killed after staging observation while executing real save functions. Exact termination instruction is uncontrolled. Not desktop UI, power loss, reboot, migration or filesystem durability proof.", "realUserDataTouched": false}
	data, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join("testdata", fmt.Sprintf("settings-interruption-%d.json", time.Now().UnixNano()))
	if e = os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	t.Log("report:", path)
}

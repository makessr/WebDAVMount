package desktop

// This opt-in test is compiled into a separate acceptance tool. It never adds
// maintenance flags to the shipped client and only operates below its own runs/.
import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
	"unsafe"
)

type vmCacheBaseline struct {
	Version  string            `json:"version"`
	Files    map[string]string `json:"files"`
	Profiles string            `json:"profiles"`
}

// Double-clicking this separate tool must never run the whole project suite.
func TestMain(m *testing.M) {
	exe, _ := os.Executable()
	if strings.EqualFold(filepath.Base(exe), "RecoveryCheck.exe") {
		allowed := map[string]bool{"-test.run=^TestVMCacheRecoveryHarness$": true, "-test.count=1": true, "-test.timeout=7m": true, "-test.v": true}
		valid := os.Getenv("WEBDAVMOUNT_VM_ACTION") != "" && len(os.Args) == 5
		seen := map[string]bool{}
		for _, arg := range os.Args[1:] {
			if !allowed[arg] || seen[arg] {
				valid = false
			}
			seen[arg] = true
		}
		if !valid {
			fmt.Fprintln(os.Stderr, "请通过 Start-Cache.cmd、Start-Upgrade.cmd 或 Verify.cmd 运行恢复验收工具。")
			os.Exit(2)
		}
	} else {
		// go test starts in the package directory. Acceptance fixtures live at the project root.
		if cwd, err := os.Getwd(); err == nil && filepath.Base(cwd) == "windows" && filepath.Base(filepath.Dir(cwd)) == "desktop" {
			project := filepath.Join(cwd, "..", "..")
			if err := os.Chdir(project); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
		}
	}
	os.Exit(m.Run())
}

func vmHarnessHash(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func vmHarnessFixtureFile(t *testing.T, file string, data []byte) {
	t.Helper()
	f, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	closed := f.Close()
	if e != nil || closed != nil {
		t.Fatal(e, closed)
	}
}
func vmHarnessWrite(t *testing.T, file string, value any) {
	t.Helper()
	data, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	c := f.Close()
	if e != nil || c != nil {
		t.Fatal(e, c)
	}
}
func vmHarnessRead(t *testing.T, file string, value any) {
	t.Helper()
	if e := noReparse(file); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(file)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		t.Fatal("invalid fixture manifest", e)
	}
	data, e := os.ReadFile(file)
	if e != nil || json.Unmarshal(data, value) != nil {
		t.Fatal("unreadable fixture manifest", e)
	}
}
func vmHarnessCacheHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, name := range []string{"vfs", "vfsMeta"} {
		tree := filepath.Join(root, name)
		e := filepath.WalkDir(tree, func(file string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if e = noReparse(file); e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			info, e := d.Info()
			if e != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
				return fmt.Errorf("unexpected fixture file")
			}
			b, e := os.ReadFile(file)
			if e != nil {
				return e
			}
			rel, e := filepath.Rel(root, file)
			if e != nil {
				return e
			}
			result[rel] = vmHarnessHash(b)
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	return result
}
func vmHarnessOwnJob(t *testing.T) {
	t.Helper()
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); e != nil {
		windows.CloseHandle(job)
		t.Fatal(e)
	}
	if e = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); e != nil {
		windows.CloseHandle(job)
		t.Fatal(e)
	} // Keep the job handle until process exit: closing it here would terminate this verifier too.
}

func TestVMCacheRecoveryHarness(t *testing.T) {
	action := os.Getenv("WEBDAVMOUNT_VM_ACTION")
	if action == "" {
		t.Skip("standalone VM acceptance tool only")
	}
	if action != "prepare" && action != "arm" && action != "verify" {
		t.Fatal("invalid fixture action")
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	kit := filepath.Dir(exe)
	id := os.Getenv("WEBDAVMOUNT_VM_RUN")
	if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(id) {
		t.Fatal("invalid isolated run ID")
	}
	root := filepath.Join(kit, "runs", id)
	if e = noReparse(root); e != nil {
		t.Fatal(e)
	}
	var marker struct {
		Format   string `json:"format"`
		Scenario string `json:"scenario"`
		Phase    string `json:"phase"`
		KitPath  string `json:"kitPath"`
		Version  string `json:"clientVersion"`
	}
	vmHarnessRead(t, filepath.Join(root, "case.json"), &marker)
	phases := map[string]bool{"ready": true, "published": true, "settings": true, "engine": true, "history": true, "finished": true}
	if marker.Format != "WebDAVMount-VM-Recovery-1" || marker.Scenario != "cache" || marker.Version != appVersion || !phases[marker.Phase] || !strings.EqualFold(filepath.Clean(marker.KitPath), filepath.Clean(kit)) {
		t.Fatal("fixture marker mismatch")
	}
	state := filepath.Join(root, "state")
	source := filepath.Join(state, "cache")
	engine := filepath.Join(kit, "runtime", "rclone.exe")
	if e = noReparse(engine); e != nil {
		t.Fatal(e)
	}
	if action == "prepare" {
		if _, e = os.Lstat(state); !os.IsNotExist(e) {
			t.Fatal("fixture state already exists")
		}
		for _, name := range []string{"vfs", "vfsMeta"} {
			if e = os.MkdirAll(filepath.Join(source, name), 0700); e != nil {
				t.Fatal(e)
			}
		}
		if e = os.Mkdir(filepath.Join(root, "target"), 0700); e != nil {
			t.Fatal(e)
		}
		for i := 0; i < 16; i++ {
			file := filepath.Join(source, "vfs", fmt.Sprintf("中文-%02d.bin", i))
			vmHarnessFixtureFile(t, file, []byte(strings.Repeat(fmt.Sprintf("synthetic-%02d-", i), 4096)))
		}
		vmHarnessFixtureFile(t, filepath.Join(source, "vfsMeta", "fixture.json"), []byte(`{"synthetic":true}`))
		seed := &DesktopService{dir: state}
		if e = seed.writeCacheSettings(CacheSettings{MaxGiB: 2}); e != nil {
			t.Fatal(e)
		}
		if e = seed.persist([]Profile{}); e != nil {
			t.Fatal(e)
		}
		profiles, e := os.ReadFile(filepath.Join(state, "profiles.enc"))
		if e != nil {
			t.Fatal(e)
		}
		vmHarnessWrite(t, filepath.Join(root, "baseline.json"), vmCacheBaseline{Version: appVersion, Files: vmHarnessCacheHashes(t, source), Profiles: vmHarnessHash(profiles)})
		fmt.Println("PREPARED: isolated cache fixture", id)
		return
	}
	var baseline vmCacheBaseline
	vmHarnessRead(t, filepath.Join(root, "baseline.json"), &baseline)
	if baseline.Version != appVersion || len(baseline.Files) != 17 {
		t.Fatal("fixture baseline mismatch")
	}
	// Confirm ownership before reading profiles or starting any real engine.
	if e = noReparse(filepath.Join(state, "profiles.enc")); e != nil {
		t.Fatal(e)
	}
	profileInfo, e := os.Stat(filepath.Join(state, "profiles.enc"))
	if e != nil || !profileInfo.Mode().IsRegular() || profileInfo.Size() > 2<<20 {
		t.Fatal("fixture profiles size invalid", e)
	}
	profileBytes, e := os.ReadFile(filepath.Join(state, "profiles.enc"))
	if e != nil || vmHarnessHash(profileBytes) != baseline.Profiles {
		t.Fatal("fixture profiles changed before engine startup", e)
	}
	var config CacheSettings
	vmHarnessRead(t, filepath.Join(state, "cache-settings.json"), &config)
	if (config.BaseDir != "" && !strings.EqualFold(filepath.Clean(config.BaseDir), filepath.Join(root, "target"))) || (config.MaxGiB != 2 && config.MaxGiB != 3) {
		t.Fatal("fixture cache settings escaped owned directories")
	}
	vmHarnessOwnJob(t)
	s, e := newDesktop(state, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	if len(s.profiles) != 0 {
		t.Fatal("fixture unexpectedly contains connections")
	}
	if action == "arm" {
		mode := os.Getenv("WEBDAVMOUNT_VM_MODE")
		if mode != "process" && mode != "poweroff" {
			t.Fatal("invalid interruption mode")
		}
		s.migrationCommitHook = func(point string) {
			if point != marker.Phase {
				return
			}
			vmHarnessWrite(t, filepath.Join(root, "READY.json"), map[string]any{"phase": point, "version": appVersion, "utc": time.Now().UTC(), "mode": mode})
			fmt.Println("READY_FOR_VM_POWER_OFF:", point, "run", id)
			if mode == "process" {
				os.Exit(91)
			}
			time.Sleep(5 * time.Minute)
			vmHarnessWrite(t, filepath.Join(root, "WAIT_EXPIRED.json"), map[string]any{"phase": point})
			os.Exit(92)
		}
		if _, e = s.MigrateCache(CacheSettings{BaseDir: filepath.Join(root, "target"), MaxGiB: 3}); e != nil {
			t.Fatal(e)
		}
		t.Fatal("requested commit point not reached")
	}
	var ready struct {
		Phase   string `json:"phase"`
		Version string `json:"version"`
	}
	vmHarnessRead(t, filepath.Join(root, "READY.json"), &ready)
	if ready.Phase != marker.Phase || ready.Version != appVersion {
		t.Fatal("interruption marker mismatch")
	}
	if !reflect.DeepEqual(baseline.Files, vmHarnessCacheHashes(t, source)) {
		t.Fatal("source fixture bytes changed")
	}
	if !reflect.DeepEqual(baseline.Files, vmHarnessCacheHashes(t, s.cacheRoot)) {
		t.Fatal("restart selected incomplete cache")
	}
	selected := s.cacheRoot
	if s.PendingCacheMigration().Available {
		result, e := s.ResumeCacheMigration()
		if e != nil || result.Phase != "done" {
			t.Fatal("resume failed", result, e)
		}
	} else if marker.Phase != "finished" {
		t.Fatal("pending migration disappeared")
	}
	if s.PendingCacheMigration().Available || len(s.CacheHistory().Entries) != 1 || !s.engineOnline() {
		t.Fatal("recovery state incomplete")
	}
	profiles, e := os.ReadFile(filepath.Join(state, "profiles.enc"))
	if e != nil || vmHarnessHash(profiles) != baseline.Profiles {
		t.Fatal("connection file changed", e)
	}
	if !reflect.DeepEqual(baseline.Files, vmHarnessCacheHashes(t, s.cacheRoot)) || !reflect.DeepEqual(baseline.Files, vmHarnessCacheHashes(t, source)) {
		t.Fatal("recovered cache bytes mismatch")
	}
	vmHarnessWrite(t, filepath.Join(root, "cache-result-"+randomID()+".json"), map[string]any{"status": "PASS_CACHE_RECOVERY", "clientImplementation": appVersion, "phase": marker.Phase, "selectedOnRestart": selected, "currentCache": s.cacheRoot, "sourceUnchanged": true, "profilesUnchanged": true, "files": len(baseline.Files), "physicalPowerOffProven": false, "scope": "synthetic cache; real migration/recovery functions and engine; not desktop UI or real VFS indexed-file semantics"})
	fmt.Println("PASS_CACHE_RECOVERY:", id)
}

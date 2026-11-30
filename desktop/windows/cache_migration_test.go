package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"golang.org/x/sys/windows"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func migrationTestDesktop(t *testing.T) *DesktopService {
	t.Helper()
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Skip("needs rclone")
	}
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s
}
func migrationSparseFixture(t *testing.T, path string, size int64) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0700)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var returned uint32
	if err = windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &returned, nil); err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int64{0, size / 2, size - 9} {
		if _, err = f.WriteAt([]byte("rangeData"), offset); err != nil {
			t.Fatal(err)
		}
	}
	f.Sync()
}

func TestCacheMigrationVerifiedSparseCopyAndRetainsSource(t *testing.T) {
	s := migrationTestDesktop(t)
	old := s.cacheRoot
	sparse := filepath.Join(old, "vfs", "中文 # % & +", "数据.bin")
	migrationSparseFixture(t, sparse, 64<<20)
	os.MkdirAll(filepath.Join(old, "vfsMeta", "中文 # % & +"), 0700)
	os.WriteFile(filepath.Join(old, "vfsMeta", "中文 # % & +", "数据.bin"), []byte(`{"ranges":[1,2]}`), 0600)
	os.MkdirAll(filepath.Join(old, "vfs", "空文件夹"), 0700)
	os.WriteFile(filepath.Join(old, "不要搬移.txt"), []byte("keep"), 0600)
	target := CacheSettings{BaseDir: t.TempDir(), MaxGiB: 3}
	preview, err := s.PreviewCacheMigration(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(preview.Target); !os.IsNotExist(err) {
		t.Fatal("preview created target")
	}
	result, err := s.MigrateCache(target)
	if err != nil {
		t.Fatal(result, err)
	}
	if result.Phase != "done" || result.Active || result.TotalFiles != 2 || result.Files != 2 || s.cacheRoot != preview.Target || s.cacheSettings.MaxGiB != 3 {
		t.Fatal(result)
	}
	for _, relative := range []string{filepath.Join("vfs", "中文 # % & +", "数据.bin"), filepath.Join("vfsMeta", "中文 # % & +", "数据.bin")} {
		a, e := os.ReadFile(filepath.Join(old, relative))
		if e != nil {
			t.Fatal(e)
		}
		b, e := os.ReadFile(filepath.Join(s.cacheRoot, relative))
		if e != nil || sha256.Sum256(a) != sha256.Sum256(b) {
			t.Fatal("hash mismatch", e)
		}
	}
	if _, err = os.Stat(filepath.Join(old, "不要搬移.txt")); err != nil {
		t.Fatal("source unknown file removed")
	}
	if _, err = os.Stat(filepath.Join(s.cacheRoot, "不要搬移.txt")); !os.IsNotExist(err) {
		t.Fatal("unknown file copied")
	}
	if _, err = os.Stat(filepath.Join(s.cacheRoot, "vfs", "空文件夹")); err != nil {
		t.Fatal("empty directory lost")
	}
	allocated, err := fileAllocatedBytes(filepath.Join(s.cacheRoot, "vfs", "中文 # % & +", "数据.bin"))
	if err != nil || allocated >= 64<<20 {
		t.Fatal("sparse state lost", allocated, err)
	}
	loaded, err := newDesktop(s.dir, s.cmd.Path)
	if err != nil {
		t.Fatal(err)
	}
	loaded.close()
	if loaded.cacheRoot != s.cacheRoot {
		t.Fatal("new settings did not persist")
	}
}

func TestCacheMigrationRejectsOverlapExistingTargetAndBusy(t *testing.T) {
	s := migrationTestDesktop(t)
	pid := s.cmd.Process.Pid
	for _, config := range []CacheSettings{s.cacheSettings, {BaseDir: s.cacheRoot, MaxGiB: 2}, {BaseDir: "relative", MaxGiB: 2}} {
		if _, err := s.PreviewCacheMigration(config); err == nil {
			t.Fatal("accepted invalid or overlapping target")
		}
	}
	config := CacheSettings{BaseDir: t.TempDir(), MaxGiB: 2}
	target, _ := s.cachePath(config)
	os.MkdirAll(target, 0700)
	sentinel := filepath.Join(target, "keep.txt")
	os.WriteFile(sentinel, []byte("keep"), 0600)
	if _, err := s.MigrateCache(config); err == nil {
		t.Fatal("merged into occupied target")
	}
	data, _ := os.ReadFile(sentinel)
	if string(data) != "keep" || pid != s.cmd.Process.Pid {
		t.Fatal("preflight changed existing files or engine")
	}
	_, finish, err := s.beginOperation("busy")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if _, err = s.MigrateCache(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 2}); err == nil {
		t.Fatal("migration overlapped another operation")
	}
}

func TestCacheMigrationCancellationAndCommitFailureKeepOriginalSettings(t *testing.T) {
	s := migrationTestDesktop(t)
	old := s.cacheRoot
	original, _ := json.Marshal(s.cacheSettings)
	settingsPath := filepath.Join(s.dir, "cache-settings.json")
	os.WriteFile(settingsPath, original, 0600)
	migrationSparseFixture(t, filepath.Join(old, "vfs", "cancel.bin"), 512<<20)
	completed := make(chan error, 1)
	go func() { _, err := s.MigrateCache(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 2}); completed <- err }()
	deadline := time.Now().Add(10 * time.Second)
	cancelled := false
	for time.Now().Before(deadline) {
		p := s.CacheMigrationStatus()
		if p.Active && p.Phase == "verifying" {
			s.CancelOperation()
			cancelled = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !cancelled {
		t.Fatal("could not observe cancellable verify phase")
	}
	if err := <-completed; err == nil || !strings.Contains(err.Error(), "取消") {
		t.Fatal(err)
	}
	result := s.CacheMigrationStatus()
	history := s.CacheHistory()
	if len(history.Entries) != 1 || history.Entries[0].Kind != "incomplete" || history.Entries[0].Path != result.RetainedDirectory {
		t.Fatal("cancelled stage was not registered", history)
	}
	if result.Phase != "cancelled" || result.Active || result.RetainedDirectory == "" || s.cacheRoot != old || !s.engineOnline() {
		t.Fatal(result)
	}
	after, _ := os.ReadFile(settingsPath)
	if !bytes.Equal(original, after) {
		t.Fatal("cancel changed settings")
	}
	// Lock only our fixture settings file: switching must fail without replacing it.
	if err := s.DiscardCacheMigration(); err != nil {
		t.Fatal(err)
	}
	lock, _, err := migrationOpen(settingsPath, windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.MigrateCache(CacheSettings{BaseDir: t.TempDir(), MaxGiB: 4})
	lock.Close()
	if err == nil || s.cacheRoot != old || !s.engineOnline() {
		t.Fatal("failed commit switched cache", err)
	}
	after, _ = os.ReadFile(settingsPath)
	if !bytes.Equal(original, after) {
		t.Fatal("commit failure changed settings")
	}
	if _, err = os.Stat(filepath.Join(old, "vfs", "cancel.bin")); err != nil {
		t.Fatal("original removed")
	}
}

func TestMigrationFileVerificationDetectsCorruptionAndCancellation(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	os.WriteFile(source, []byte("right"), 0600)
	os.WriteFile(target, []byte("wrong"), 0600)
	info, _ := os.Stat(source)
	entry := migrationEntry{Size: info.Size(), Modified: info.ModTime()}
	if err := verifyMigrationFile(context.Background(), source, target, entry, func(int64) {}); err == nil {
		t.Fatal("corruption passed SHA256 check")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyMigrationFile(ctx, source, filepath.Join(root, "cancelled"), entry, func(int64) {}); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestMigrationSparseRangesAcrossMultipleQueryBatches(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "sparse"), filepath.Join(root, "copied")
	migrationSparseFixture(t, source, 128<<20)
	f, err := os.OpenFile(source, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if _, err = f.WriteAt([]byte{byte(i), 1, 2, 3}, int64(i)*262144); err != nil {
			t.Fatal(err)
		}
	}
	f.Sync()
	f.Close()
	f, err = os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	ranges, err := migrationRanges(f, 128<<20, true)
	f.Close()
	if err != nil || len(ranges) < 256 {
		t.Fatal("multi-batch range query not exercised", len(ranges), err)
	}
	info, _ := os.Stat(source)
	entry := migrationEntry{Size: info.Size(), Modified: info.ModTime()}
	if err = copyMigrationFile(context.Background(), source, target, entry, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if err = verifyMigrationFile(context.Background(), source, target, entry, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	allocated, err := fileAllocatedBytes(target)
	if err != nil || allocated >= 128<<20 {
		t.Fatal("sparse range copy expanded", allocated, err)
	}
}

func TestCacheMigrationRealVFSReuseAndMountedGuard(t *testing.T) {
	testCacheMigrationRealVFSReuse(t, false)
}

func TestCacheMigrationRealVFSReuseAfterPublicationInterruption(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MIGRATION_INTERRUPTION") != "1" {
		t.Skip("opt-in migration interruption acceptance")
	}
	testCacheMigrationRealVFSReuse(t, true)
}

func testCacheMigrationRealVFSReuse(t *testing.T, interrupt bool) {
	t.Helper()
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(engine); err != nil {
		t.Skip("needs rclone")
	}
	root := t.TempDir()
	state := filepath.Join(root, "state")
	original, err := newDesktop(state, engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if original.engineOnline() {
			original.close()
		}
	})
	s := original
	source := t.TempDir()
	wanted := bytes.Repeat([]byte("verified cache content\n"), 400000)
	name := "真实缓存 # %.bin"
	os.WriteFile(filepath.Join(source, name), wanted, 0600)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	server := exec.Command(s.cmd.Path, "serve", "webdav", source, "--addr", addr)
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	ready := false
	for i := 0; i < 50; i++ {
		conn, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			conn.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("DAV server not ready")
	}
	upstream, _ := url.Parse("http://" + addr)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	var gets atomic.Int32
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			gets.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		letter := string(c) + ":"
		if _, e := os.Stat(letter + `\`); os.IsNotExist(e) {
			drive = letter
			break
		}
	}
	if drive == "" {
		t.Fatal("needs free drive")
	}
	profile, err := s.Save(Profile{Name: "迁移真实缓存", URL: front.URL, Drive: drive})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Mount(profile.ID); err != nil {
		t.Fatal(err)
	}
	target := CacheSettings{BaseDir: filepath.Join(root, "target"), MaxGiB: 3}
	if err := os.Mkdir(target.BaseDir, 0700); err != nil {
		t.Fatal(err)
	}
	pid := s.cmd.Process.Pid
	if _, err = s.MigrateCache(target); err == nil || s.cmd.Process.Pid != pid {
		t.Fatal("migration allowed while mounted", err)
	}
	data, err := os.ReadFile(drive + `\` + name)
	if err != nil || sha256.Sum256(data) != sha256.Sum256(wanted) {
		t.Fatal("initial read", err)
	}
	if gets.Load() == 0 {
		t.Fatal("proxy did not observe initial download")
	}
	if err = s.Unmount(profile.ID); err != nil {
		t.Fatal(err)
	}
	old := s.cacheRoot
	trace := func(label string, root string) {
		filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if !d.IsDir() {
				relative, _ := filepath.Rel(root, path)
				info, _ := d.Info()
				if strings.HasPrefix(relative, "vfsMeta") {
					data, _ := os.ReadFile(path)
					t.Logf("%s %s %s", label, relative, string(data))
				} else {
					t.Logf("%s %s size=%d", label, relative, info.Size())
				}
			}
			return nil
		})
	}
	trace("before migration", old)
	if interrupt {
		s.close()
		interruptMigrationProcess(t, root, "published")
		s, err = newDesktop(state, engine)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		if s.cacheRoot != old || !s.PendingCacheMigration().Available {
			t.Fatal("restart did not retain the original cache and pending task")
		}
		result, err := s.ResumeCacheMigration()
		if err != nil || result.Phase != "done" || result.ReusedFiles < 1 || s.PendingCacheMigration().Available {
			t.Fatal("could not resume the verified real-cache migration", result, err)
		}
		t.Log("resumed the same migration after terminating the process following directory publication")
	} else if result, err := s.MigrateCache(target); err != nil {
		t.Fatal(result, err)
	}
	var copiedPath string
	filepath.WalkDir(filepath.Join(s.cacheRoot, "vfs"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == name {
			copiedPath = path
		}
		return nil
	})
	if copiedPath == "" {
		t.Fatal("actual VFS data not copied")
	}
	data, err = os.ReadFile(copiedPath)
	if err != nil || sha256.Sum256(data) != sha256.Sum256(wanted) {
		t.Fatal("migrated VFS content mismatch", err)
	}
	if _, err = os.Stat(old); err != nil {
		t.Fatal("old cache missing")
	}
	before := gets.Load()
	trace("after migration", s.cacheRoot)
	if err = s.Mount(profile.ID); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(drive + `\` + name)
	if err != nil || sha256.Sum256(data) != sha256.Sum256(wanted) {
		t.Fatal("read after migration", err)
	}
	if gets.Load() != before {
		trace("after read", s.cacheRoot)
		t.Fatal("migrated cache was redownloaded", before, gets.Load())
	}
	if err = os.WriteFile(drive+`\禁止写入.txt`, []byte("no"), 0600); err == nil {
		t.Fatal("migration changed read-only behavior")
	}
	if _, err = os.Stat(filepath.Join(source, "禁止写入.txt")); !os.IsNotExist(err) {
		t.Fatal("remote source changed")
	}
	if err = s.Unmount(profile.ID); err != nil {
		t.Fatal(err)
	}
	t.Logf("verified %d bytes; second read reused migrated VFS cache with no additional GET; source and old cache retained", len(wanted))
}

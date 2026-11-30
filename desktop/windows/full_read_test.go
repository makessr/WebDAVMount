package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in: materializes a 1 GiB source and a complete VFS cache in test-owned
// temporary folders. It never uses a saved account or changes the host network.
func TestGiBCompleteReadAndCachedServiceOutage(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_FULL_READ_ACCEPTANCE") != "1" {
		t.Skip("set WEBDAVMOUNT_FULL_READ_ACCEPTANCE=1 for the complete 1 GiB read acceptance")
	}
	engine, _ := filepath.Abs("bin/rclone.exe")
	if _, err := os.Stat(engine); err != nil {
		t.Fatal(err)
	}
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, err := os.Stat(d + `\`); os.IsNotExist(err) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("a free drive letter is required")
	}
	source := t.TempDir()
	const size int64 = 1 << 30
	const name = "完整读取-1GiB.bin"
	original := filepath.Join(source, name)
	f, err := os.Create(original)
	if err != nil {
		t.Fatal(err)
	}
	expected := sha256.New()
	block := make([]byte, 1<<20)
	for i := range block {
		block[i] = byte(i % 251)
	}
	for offset := int64(0); offset < size; offset += int64(len(block)) {
		binary.LittleEndian.PutUint64(block, uint64(offset))
		if _, err = io.MultiWriter(f, expected).Write(block); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	wanted := expected.Sum(nil)
	if err = os.WriteFile(filepath.Join(source, "未缓存.txt"), []byte("uncached-after-restart"), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	var server *exec.Cmd
	stop := func() {
		if server != nil {
			server.Process.Kill()
			server.Wait()
			server = nil
		}
	}
	t.Cleanup(stop)
	start := func() {
		server = exec.Command(engine, "serve", "webdav", source, "--addr", addr)
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 50; i++ {
			conn, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
			if e == nil {
				conn.Close()
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("local service did not start")
	}
	start()
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	profile, err := s.Save(Profile{Name: "完整读取验收", URL: "http://" + addr, Drive: drive})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Mount(profile.ID); err != nil {
		t.Fatal(err)
	}
	digest := func(path string) (int64, []byte, time.Duration) {
		t.Helper()
		started := time.Now()
		file, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		h := sha256.New()
		n, e := io.CopyBuffer(h, file, make([]byte, 1<<20))
		closeErr := file.Close()
		if e != nil || closeErr != nil {
			t.Fatal("complete read failed", e, closeErr)
		}
		return n, h.Sum(nil), time.Since(started)
	}
	check := func(path string) time.Duration {
		t.Helper()
		n, hash, elapsed := digest(path)
		if n != size || !bytes.Equal(hash, wanted) {
			t.Fatalf("full read mismatch: bytes=%d hash=%x", n, hash)
		}
		return elapsed
	}
	mountedPath := filepath.Join(drive+`\`, name)
	onlineTime := check(mountedPath)
	// Verify the actual VFS data file, independently of the Windows file cache.
	cacheFile := ""
	if err = filepath.WalkDir(filepath.Join(s.cacheRoot, "vfs"), func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() && d.Name() == name {
			if cacheFile != "" {
				t.Fatal("ambiguous cached data file")
			}
			cacheFile = path
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if cacheFile == "" {
		t.Fatal("complete VFS cache was not created")
	}
	cacheTime := check(cacheFile)
	stop()
	offlineTime := check(mountedPath)
	if _, err = os.ReadFile(drive + `\未缓存.txt`); err == nil {
		t.Fatal("uncached file unexpectedly read while service was stopped")
	}
	start()
	data, err := os.ReadFile(drive + `\未缓存.txt`)
	if err != nil || string(data) != "uncached-after-restart" {
		t.Fatal("uncached read did not recover", err)
	}
	if err = os.WriteFile(drive+`\must-not-create.txt`, []byte("write"), 0600); err == nil {
		t.Fatal("mount allowed a write")
	}
	sourceTime := check(original)
	if _, err = os.Stat(filepath.Join(source, "must-not-create.txt")); !os.IsNotExist(err) {
		t.Fatal("source was modified")
	}
	if err = s.Unmount(profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(drive + `\`); !os.IsNotExist(err) {
		t.Fatal("drive was not released", err)
	}
	report := map[string]any{"status": "PASS", "bytes": size, "sha256": hex.EncodeToString(wanted), "onlineReadMs": onlineTime.Milliseconds(), "cacheFileReadMs": cacheTime.Milliseconds(), "serviceStoppedReadMs": offlineTime.Milliseconds(), "sourceRecheckMs": sourceTime.Milliseconds(), "uncachedReadRejected": true, "uncachedReadRecovered": true, "writeRejected": true, "sourceUnchanged": true, "driveReleased": true}
	payload, _ := json.MarshalIndent(report, "", "  ")
	t.Log(string(payload))
	if output := os.Getenv("WEBDAVMOUNT_FULL_READ_REPORT"); output != "" {
		reportFile, e := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = reportFile.Write(payload)
		closeErr := reportFile.Close()
		if e != nil || closeErr != nil {
			t.Fatal(e, closeErr)
		}
	}
}

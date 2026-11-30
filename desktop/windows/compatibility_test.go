package desktop

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Opt-in: creates 64 MiB of synthetic data and mounts two unused drive letters.
func TestLargeDirectoryRandomReadsAndMountIsolation(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_ACCEPTANCE") != "1" {
		t.Skip("set WEBDAVMOUNT_ACCEPTANCE=1 for the local compatibility acceptance")
	}
	runReadCompatibility(t, 1500, 64<<20)
}

// Kept separate so the larger fixture cannot be enabled by the smaller test's flag.
func TestTenThousandEntriesAndGiBRandomReads(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_LARGE_ACCEPTANCE") != "1" {
		t.Skip("set WEBDAVMOUNT_LARGE_ACCEPTANCE=1 for the 1 GiB compatibility acceptance")
	}
	runReadCompatibility(t, 10000, 1<<30)
}

// Separate from the GiB fixture: exercises real DAV and filesystem enumeration,
// rather than only a synthetic RC JSON response or a frontend algorithm.
func TestHundredThousandRealDAVEntries(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_100K_ACCEPTANCE") != "1" {
		t.Skip("set WEBDAVMOUNT_100K_ACCEPTANCE=1 for 100004 real local DAV entries")
	}
	runReadCompatibility(t, 100000, 64<<20)
}

func runReadCompatibility(t *testing.T, fileCount int, bigSize int64) {
	t.Helper()
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(engine); err != nil {
		t.Fatal(err)
	}
	var drives []string
	for c := 'Z'; c >= 'D' && len(drives) < 2; c-- {
		d := string(c) + ":"
		if _, err := os.Stat(d + `\`); os.IsNotExist(err) {
			drives = append(drives, d)
		}
	}
	if len(drives) != 2 {
		t.Fatal("需要两个空闲盘符")
	}
	sourceA, sourceB := t.TempDir(), t.TempDir()
	for i := 0; i < fileCount; i++ {
		name := fmt.Sprintf("文件-%04d #%%&+.txt", i)
		if err := os.WriteFile(filepath.Join(sourceA, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bigPath := filepath.Join(sourceA, "随机读取.bin")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1<<20)
	for offset := int64(0); offset < bigSize; offset += int64(len(buffer)) {
		for i := range buffer {
			buffer[i] = byte((offset + int64(i)) % 251)
		}
		if _, err := f.Write(buffer); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	specialDir := "中文目录 # % & +"
	if err := os.Mkdir(filepath.Join(sourceA, specialDir), 0700); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ root, name, content string }{
		{filepath.Join(sourceA, specialDir), "嵌套 # % & +.txt", "encoded-path-ok"},
		{sourceA, "同名文件.txt", "from-A"}, {sourceB, "同名文件.txt", "from-B"},
		{sourceA, "恢复后读取.txt", "A-recovered-uncached"},
		{sourceB, "独立读取.txt", "B-available-uncached"},
	} {
		if err := os.WriteFile(filepath.Join(item.root, item.name), []byte(item.content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	digest := func() []byte {
		f, err := os.Open(bigPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.Copy(h, f); err != nil {
			t.Fatal(err)
		}
		return h.Sum(nil)
	}
	before := digest()
	serve := func(root string) (string, func(), func()) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		var process *exec.Cmd
		stop := func() {
			if process != nil {
				process.Process.Kill()
				process.Wait()
				process = nil
			}
		}
		t.Cleanup(stop)
		start := func() {
			process = exec.Command(engine, "serve", "webdav", root, "--addr", addr)
			if err := process.Start(); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 50; i++ {
				conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
				if err == nil {
					conn.Close()
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
			t.Fatal("本机WebDAV未启动")
		}
		start()
		return "http://" + addr, stop, start
	}
	urlA, stopA, startA := serve(sourceA)
	urlB, _, _ := serve(sourceB)
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	pA, err := s.Save(Profile{Name: "验收A", URL: urlA, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	pB, err := s.Save(Profile{Name: "验收B", URL: urlB, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	listing, err := s.Browse(pA.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	wantEntries := fileCount + 4
	listed := listing["list"].([]any)
	if got := len(listed); got != wantEntries {
		t.Fatalf("目录条目数=%d，期望%d", got, wantEntries)
	}
	t.Logf("%d-entry Browse: %s", wantEntries, time.Since(started))
	listedNames := make(map[string]bool, len(listed))
	for _, item := range listed {
		name, ok := item.(map[string]any)["Name"].(string)
		if !ok || listedNames[name] {
			t.Fatalf("目录包含无效或重复名称: %q", name)
		}
		listedNames[name] = true
	}
	for i := 0; i < fileCount; i++ {
		name := fmt.Sprintf("文件-%04d #%%&+.txt", i)
		if !listedNames[name] {
			t.Fatalf("API目录遗漏%s", name)
		}
	}
	for _, p := range []Profile{pA, pB} {
		if err := s.Mount(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []struct{ drive, want string }{{drives[0], "from-A"}, {drives[1], "from-B"}} {
		data, err := os.ReadFile(p.drive + `\同名文件.txt`)
		if err != nil || string(data) != p.want {
			t.Fatalf("同名文件隔离失败: %q %v", data, err)
		}
	}
	entries, err := os.ReadDir(drives[0] + `\`)
	if err != nil || len(entries) != wantEntries {
		t.Fatalf("盘符目录不完整: %d %v", len(entries), err)
	}
	for _, entry := range entries {
		if !listedNames[entry.Name()] {
			t.Fatalf("盘符目录名称与API不一致: %q", entry.Name())
		}
		delete(listedNames, entry.Name())
	}
	if len(listedNames) != 0 {
		t.Fatal("盘符目录遗漏API返回的名称")
	}
	data, err := os.ReadFile(filepath.Join(drives[0]+`\`, specialDir, "嵌套 # % & +.txt"))
	if err != nil || string(data) != "encoded-path-ok" {
		t.Fatalf("特殊路径: %q %v", data, err)
	}
	mounted, err := os.Open(drives[0] + `\随机读取.bin`)
	if err != nil {
		t.Fatal(err)
	}
	defer mounted.Close()
	info, err := mounted.Stat()
	if err != nil || info.Size() != bigSize {
		t.Fatalf("大文件长度不正确: %v %v", info, err)
	}
	started = time.Now()
	var wg sync.WaitGroup
	for _, offset := range []int64{0, 1, (1 << 20) - 2048, bigSize / 8, bigSize / 4, bigSize/2 - 1024, bigSize * 3 / 4, bigSize - 4096} {
		wg.Add(1)
		go func(offset int64) {
			defer wg.Done()
			data := make([]byte, 4096)
			if n, err := mounted.ReadAt(data, offset); err != nil || n != len(data) {
				t.Errorf("ReadAt(%d): %d %v", offset, n, err)
				return
			}
			for i, b := range data {
				if b != byte((offset+int64(i))%251) {
					t.Errorf("随机读取内容错误，偏移%d", offset+int64(i))
					return
				}
			}
		}(offset)
	}
	wg.Wait()
	t.Logf("%d MiB file, 8 concurrent random reads: %s", bigSize>>20, time.Since(started))
	if n, err := mounted.ReadAt(make([]byte, 2), bigSize-1); n != 1 || err != io.EOF {
		t.Errorf("EOF: %d %v", n, err)
	}
	if err := mounted.Close(); err != nil {
		t.Fatal(err)
	}
	stopA()
	if _, err := s.Browse(pA.ID, ""); err == nil {
		t.Fatal("中断的服务未报错")
	}
	if _, err := s.Browse(pB.ID, ""); err != nil {
		t.Fatal("A故障影响B目录", err)
	}
	data, err = os.ReadFile(drives[1] + `\独立读取.txt`)
	if err != nil || string(data) != "B-available-uncached" {
		t.Fatalf("A故障影响B未缓存读取: %q %v", data, err)
	}
	startA()
	if _, err := s.Browse(pA.ID, ""); err != nil {
		t.Fatal("A恢复后目录失败", err)
	}
	data, err = os.ReadFile(drives[0] + `\恢复后读取.txt`)
	if err != nil || string(data) != "A-recovered-uncached" {
		t.Fatalf("A恢复未缓存读取失败: %q %v", data, err)
	}
	if !bytes.Equal(before, digest()) {
		t.Fatal("源文件哈希改变")
	}
	for _, p := range []Profile{pA, pB} {
		if err := s.Unmount(p.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, drive := range drives {
		if _, err := os.Stat(drive + `\`); !os.IsNotExist(err) {
			t.Fatalf("盘符%s未清理: %v", drive, err)
		}
	}
	t.Log("PASS: two mounts isolated; remote restart recovered; source unchanged; both letters released")
}

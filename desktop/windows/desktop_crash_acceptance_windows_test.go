package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Exercises the shipped desktop process and its Job, rather than a service
// running in the test process. No user profile, server or occupied drive is used.
func TestReleasedDesktopCrashAndAutoMount(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_DESKTOP_CRASH") != "1" {
		t.Skip("opt-in released desktop process acceptance")
	}
	version := os.Getenv("WEBDAVMOUNT_CRASH_VERSION")
	if version == "" {
		version = "0.23.0"
	}
	exe, err := filepath.Abs("bin/WebDAVMount-" + version + ".exe")
	if err != nil {
		t.Fatal(err)
	}
	engine := filepath.Join(filepath.Dir(exe), "rclone.exe")
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		if _, e := os.Stat(string(c) + `:\`); os.IsNotExist(e) {
			drive = string(c) + ":"
			break
		}
	}
	if drive == "" {
		t.Fatal("unused drive required")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("异常退出自动挂载-只读验证\n"), 32768)
	name := "重启读取.bin"
	if err := os.WriteFile(filepath.Join(source, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	server := exec.Command(engine, "serve", "webdav", source, "--addr", addr)
	server.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("source not ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	state := filepath.Join(root, "state")
	s, err := newDesktop(state, engine)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := s.Save(Profile{Name: "隔离异常退出验收", URL: "http://" + addr, Drive: drive, AutoMount: true})
	s.close()
	if err != nil {
		t.Fatal(err)
	}
	profilePath := filepath.Join(state, "profiles.enc")
	before, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	var cycles []map[string]any
	for cycle := 0; cycle < 3; cycle++ {
		cmd := exec.Command(exe, "--data-dir", state)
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
		deadline = time.Now().Add(30 * time.Second)
		for {
			if _, e := os.Stat(filepath.Join(drive+`\`, name)); e == nil {
				break
			}
			select {
			case e := <-done:
				active = false
				t.Fatalf("desktop exited before automatic mount: %v", e)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("automatic mount timeout")
			}
			time.Sleep(100 * time.Millisecond)
		}
		got, e := os.ReadFile(filepath.Join(drive+`\`, name))
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("mounted content mismatch", e)
		}
		if e := os.WriteFile(filepath.Join(drive+`\`, "must-not-write.txt"), []byte("denied"), 0600); e == nil {
			t.Fatal("mount allowed write")
		}
		checkJournal := os.Getenv("WEBDAVMOUNT_VERIFY_SESSION_JOURNAL") == "1"
		if checkJournal {
			deadline = time.Now().Add(5 * time.Second)
			for {
				rows, e := readSessionRecovery(filepath.Join(state, sessionRecoveryFile))
				if e == nil && rows[profile.ID] == drive {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("desktop mount was not checkpointed", e)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		// Retain a process handle before killing the parent, so PID reuse cannot
		// produce a false child-exit observation.
		child, err := crashAcceptanceEngineHandle(uint32(cmd.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		if err := cmd.Process.Kill(); err != nil {
			windows.CloseHandle(child)
			t.Fatal(err)
		}
		<-done
		active = false
		result, e := windows.WaitForSingleObject(child, 10000)
		windows.CloseHandle(child)
		if e != nil || result != windows.WAIT_OBJECT_0 {
			t.Fatal("owned engine did not exit", result, e)
		}
		deadline = time.Now().Add(10 * time.Second)
		for {
			_, e := os.Stat(drive + `\`)
			if os.IsNotExist(e) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("drive not released")
			}
			time.Sleep(50 * time.Millisecond)
		}
		current, e := os.ReadFile(profilePath)
		if e != nil || !bytes.Equal(before, current) {
			t.Fatal("encrypted profiles changed", e)
		}
		items, e := os.ReadDir(source)
		if e != nil || len(items) != 1 {
			t.Fatal("source changed", e)
		}
		got, e = os.ReadFile(filepath.Join(source, name))
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("source content changed", e)
		}
		conn, e := net.DialTimeout("tcp", addr, time.Second)
		if e != nil {
			t.Fatal("independent source died with desktop", e)
		}
		conn.Close()
		if checkJournal {
			rows, e := readSessionRecovery(filepath.Join(state, sessionRecoveryFile))
			if e != nil || rows[profile.ID] != drive {
				t.Fatal("forced desktop exit lost the checkpoint", e)
			}
		}
		cycles = append(cycles, map[string]any{"cycle": cycle + 1, "engineExit": true, "driveReleased": true, "releaseMilliseconds": time.Since(started).Milliseconds(), "autoMounted": true, "readOnly": true, "profileUnchanged": true, "sourceUnchanged": true, "mountCheckpointVerified": checkJournal})
	}
	h := sha256.Sum256(data)
	report := map[string]any{"status": "PASS", "version": version, "cycles": cycles, "sha256": hex.EncodeToString(h[:]), "bytes": len(data), "scope": "Shipped desktop terminated after completed reads, then automatically remounted from isolated encrypted state. Not power loss, save/migration interruption or real-provider acceptance.", "realUserInstanceTouched": false}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", fmt.Sprintf("desktop-crash-%s-%d.json", version, time.Now().UnixNano()))
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("report:", path)
}

func crashAcceptanceEngineHandle(parent uint32) (windows.Handle, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	err = windows.Process32First(snapshot, &entry)
	for err == nil {
		if entry.ParentProcessID == parent && windows.UTF16ToString(entry.ExeFile[:]) == "rclone.exe" {
			return windows.OpenProcess(windows.SYNCHRONIZE, false, entry.ProcessID)
		}
		err = windows.Process32Next(snapshot, &entry)
	}
	return 0, errors.New("owned rclone child not found")
}

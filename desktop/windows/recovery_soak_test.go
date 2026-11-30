package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Opt-in: uses only fresh local DAV servers, isolated state and unused letters.
// This is repeated fault injection, not an overnight or real-provider soak.
func TestRepeatedTwoMountEngineRecovery(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_RECOVERY_SOAK") != "1" {
		t.Skip("set WEBDAVMOUNT_RECOVERY_SOAK=1 for 20 local recovery cycles")
	}
	started := time.Now()
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	var drives []string
	for c := 'Z'; c >= 'D' && len(drives) < 2; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drives = append(drives, d)
		}
	}
	if len(drives) != 2 {
		t.Fatal("two unused drive letters required")
	}
	state := t.TempDir()
	s, err := newDesktop(state, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	var profiles []Profile
	var roots []string
	var payloads [][]byte
	for i := 0; i < 2; i++ {
		root := t.TempDir()
		payload := bytes.Repeat([]byte(fmt.Sprintf("网盘%d-中文内容-", i)), 65536)
		if err := os.WriteFile(filepath.Join(root, "同名数据.bin"), payload, 0600); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		server := exec.Command(engine, "serve", "webdav", root, "--addr", addr)
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { server.Process.Kill(); server.Wait() })
		ready := false
		for n := 0; n < 100; n++ {
			c, e := net.DialTimeout("tcp", addr, 50*time.Millisecond)
			if e == nil {
				c.Close()
				ready = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !ready {
			t.Fatal("local DAV did not start")
		}
		p, e := s.Save(Profile{Name: fmt.Sprintf("反复恢复%d", i), URL: "http://" + addr, Drive: drives[i]})
		if e != nil {
			t.Fatal(e)
		}
		if e = s.Mount(p.ID); e != nil {
			t.Fatal(e)
		}
		profiles = append(profiles, p)
		roots = append(roots, root)
		payloads = append(payloads, payload)
	}
	type cycle struct {
		Number       int   `json:"number"`
		Milliseconds int64 `json:"milliseconds"`
		EnginePID    int   `json:"enginePID"`
	}
	cycles := []cycle{}
	for round := 1; round <= 20; round++ {
		begin := time.Now()
		if err := s.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			t.Fatal("engine exit timed out")
		}
		for _, d := range drives {
			deadline := time.Now().Add(5 * time.Second)
			for {
				_, e := os.Stat(d + `\`)
				if os.IsNotExist(e) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("drive not released", d, e)
				}
				time.Sleep(25 * time.Millisecond)
			}
		}
		result, e := s.Recover()
		if e != nil {
			t.Fatal(round, e)
		}
		for _, p := range profiles {
			if result[p.ID] != "已恢复挂载" {
				t.Fatal(round, result)
			}
		}
		// Concurrent full reads distinguish identically named files on both mounts.
		var wg sync.WaitGroup
		for i := range profiles {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				data, e := os.ReadFile(drives[i] + `\同名数据.bin`)
				if e != nil || !bytes.Equal(data, payloads[i]) {
					t.Errorf("round %d mount %d content mismatch: %v", round, i, e)
				}
			}(i)
		}
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
		for i, p := range profiles {
			if _, e := s.Browse(p.ID, ""); e != nil {
				t.Fatal(round, e)
			}
			if e := os.WriteFile(drives[i]+`\禁止写入.txt`, []byte("must fail"), 0600); e == nil {
				t.Fatal("read-only write accepted", round, i)
			}
			if _, e := os.Stat(filepath.Join(roots[i], "禁止写入.txt")); !os.IsNotExist(e) {
				t.Fatal("source changed", e)
			}
		}
		cycles = append(cycles, cycle{round, time.Since(begin).Milliseconds(), s.cmd.Process.Pid})
		t.Logf("cycle %d/20: restored both read-only mounts, parallel content verified (%d ms)", round, time.Since(begin).Milliseconds())
	}
	// A manually unmounted connection must not return on the next engine loss.
	if err := s.Unmount(profiles[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-s.done
	time.Sleep(300 * time.Millisecond)
	result, err := s.Recover()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := result[profiles[0].ID]; ok {
		t.Fatal("manual unmount was forgotten", result)
	}
	if result[profiles[1].ID] != "已恢复挂载" {
		t.Fatal(result)
	}
	if _, e := os.Stat(drives[0] + `\`); !os.IsNotExist(e) {
		t.Fatal("manually unmounted drive returned", e)
	}
	for i, root := range roots {
		data, e := os.ReadFile(filepath.Join(root, "同名数据.bin"))
		if e != nil || !bytes.Equal(data, payloads[i]) {
			t.Fatal("source content changed", e)
		}
	}
	s.close()
	for _, d := range drives {
		if _, e := os.Stat(d + `\`); !os.IsNotExist(e) {
			t.Fatal("drive retained after close", d, e)
		}
	}
	digests := []string{}
	for _, p := range payloads {
		h := sha256.Sum256(p)
		digests = append(digests, hex.EncodeToString(h[:]))
	}
	report := map[string]any{"status": "PASS", "cycles": cycles, "durationMs": time.Since(started).Milliseconds(), "sourceSHA256": digests, "manualUnmountPreserved": true, "driveCleanup": true, "scope": "20 local engine-loss cycles, two real read-only mounts; no real provider, system network change, sleep or overnight claim"}
	path := filepath.Join("testdata", fmt.Sprintf("recovery-soak-%d.json", time.Now().UnixNano()))
	data, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("report:", path)
}

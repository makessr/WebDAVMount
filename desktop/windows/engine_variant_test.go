package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An opt-in compatibility proof, not a replacement for the packaged engine.
func TestExperimentalNoSMBEngineReadOnlyMount(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_NOSMB_PROOF_ENGINE")
	if engine == "" {
		t.Skip("experimental engine proof not requested")
	}
	engine, err := filepath.Abs(engine)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := filepath.Abs("testdata")
	if !strings.HasPrefix(engine, base+string(os.PathSeparator)) || !strings.HasPrefix(filepath.Base(filepath.Dir(engine)), "engine-nosmb-") || filepath.Base(engine) != "rclone-nosmb-proof.exe" {
		t.Fatal("dedicated experimental engine required")
	}
	source := t.TempDir()
	const name = "中文只读 #%.bin"
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i % 251)
	}
	if err := os.WriteFile(filepath.Join(source, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	official, _ := filepath.Abs("bin/rclone.exe")
	server := exec.Command(official, "serve", "webdav", source, "--addr", addr)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	ready := false
	for i := 0; i < 100; i++ {
		c, e := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if e == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("local DAV server not ready")
	}
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	providers, err := s.call("config/providers", nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, v := range providers["providers"].([]any) {
		for key, value := range v.(map[string]any) {
			if strings.EqualFold(key, "name") {
				if name, ok := value.(string); ok {
					names[name] = true
				}
			}
		}
	}
	if !names["webdav"] || !names["local"] || names["smb"] {
		t.Fatal("unexpected backend registration", names)
	}
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		d := string(c) + ":"
		if _, e := os.Stat(d + `\`); os.IsNotExist(e) {
			drive = d
			break
		}
	}
	if drive == "" {
		t.Fatal("unused drive required")
	}
	p, err := s.Save(Profile{Name: "候选引擎只读验证", URL: "http://" + addr, Drive: drive})
	if err != nil {
		t.Fatal(err)
	}
	listing, err := s.Browse(p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(listing["list"].([]any)) != 1 {
		t.Fatal("wrong directory count")
	}
	if err := s.Mount(p.ID); err != nil {
		t.Fatal(err)
	}
	checkRead := func() {
		t.Helper()
		got, e := os.ReadFile(filepath.Join(drive+`\`, name))
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("mounted read mismatch", e)
		}
	}
	checkRead()
	if err := os.WriteFile(drive+`\禁止写入.txt`, []byte("must fail"), 0600); err == nil {
		t.Fatal("write accepted")
	}
	if _, err := os.Stat(filepath.Join(source, "禁止写入.txt")); !os.IsNotExist(err) {
		t.Fatal("source modified", err)
	}
	if err := s.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not exit")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, e := os.Stat(drive + `\`); os.IsNotExist(e) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("drive did not release")
		}
		time.Sleep(25 * time.Millisecond)
	}
	result, err := s.Recover()
	if err != nil || result[p.ID] != "已恢复挂载" {
		t.Fatal(result, err)
	}
	checkRead()
	s.close()
	if _, err := os.Stat(drive + `\`); !os.IsNotExist(err) {
		t.Fatal("drive remains", err)
	}
	got, err := os.ReadFile(filepath.Join(source, name))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("source changed", err)
	}
	hash := sha256.Sum256(data)
	report := map[string]any{"status": "PASS", "engine": engine, "registeredBackends": len(names), "webdavPresent": true, "localPresent": true, "smbAbsent": true, "directoryBrowse": true, "readOnlyMount": true, "specialCharacterPath": true, "fileBytes": len(data), "fileSHA256": hex.EncodeToString(hash[:]), "writeRejected": true, "engineRestartRecovery": true, "sourceUnchanged": true, "driveReleased": true, "scope": "Experimental source build only; not packaged, not a complete release compliance review"}
	encoded, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(filepath.Join(filepath.Dir(engine), "proof-results.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}
}

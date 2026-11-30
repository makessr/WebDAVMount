package desktop

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMultiProviderRealEngine(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_PROVIDER_ACCEPTANCE") != "1" {
		t.Skip("isolated loopback protocol and WinFsp acceptance")
	}
	for _, kind := range []string{"nextcloud", "ftp", "sftp", "minio"} {
		t.Run(kind, func(t *testing.T) {
			service := migrationTestDesktop(t)
			root := t.TempDir()
			contentRoot := root
			if kind == "minio" {
				contentRoot = filepath.Join(root, "test-bucket")
				if err := os.Mkdir(contentRoot, 0700); err != nil {
					t.Fatal(err)
				}
			}
			payload := []byte("isolated provider fixture")
			if err := os.WriteFile(filepath.Join(contentRoot, "test.txt"), payload, 0600); err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := listener.Addr().String()
			listener.Close()
			protocol := kind
			switch kind {
			case "nextcloud":
				protocol = "webdav"
			case "minio":
				protocol = "s3"
			}
			drives, err := connectionCopyDrives(nil)
			if err != nil || len(drives) == 0 {
				t.Fatal("no test drive available", err)
			}
			profile := Profile{Provider: kind, Name: "临时测试 " + kind, Drive: drives[0],
				URL: "http://" + addr, User: "fixtureuser", Password: "fixturepass"}
			args := []string{"serve", protocol, root, "--addr", addr, "--config", ""}
			if kind == "minio" {
				profile.URL += "/test-bucket"
				args = append(args, "--auth-key", profile.User+","+profile.Password)
			} else {
				args = append(args, "--user", profile.User, "--pass", profile.Password)
			}
			if kind == "ftp" || kind == "sftp" {
				profile.URL = kind + "://" + addr
			}
			if kind == "sftp" {
				key := filepath.Join(t.TempDir(), "server")
				tool := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh-keygen.exe")
				cmd := exec.Command(tool, "-q", "-t", "ed25519", "-N", "", "-f", key)
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				if err := cmd.Run(); err != nil {
					t.Fatal("temporary SSH host key generation", err)
				}
				blob, err := os.ReadFile(key + ".pub")
				if err != nil {
					t.Fatal(err)
				}
				fields := strings.Fields(string(blob))
				if len(fields) < 2 {
					t.Fatal("invalid generated SSH public key")
				}
				profile.HostKey = strings.Join(fields[:2], " ")
				args = append(args, "--key", key, "--authorized-keys", filepath.Join(t.TempDir(), "none"))
			}
			cmd := exec.Command(service.cmd.Path, args...)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			for until := time.Now().Add(5 * time.Second); ; {
				conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
				if err == nil {
					conn.Close()
					break
				}
				if time.Now().After(until) {
					t.Fatal("temporary protocol server did not start", err)
				}
				time.Sleep(30 * time.Millisecond)
			}
			saved, err := service.Save(profile)
			if err != nil || saved.Provider != kind || saved.Password != "" {
				t.Fatal("save failed or returned a credential", err)
			}
			browse, err := service.Browse(saved.ID, "")
			if err != nil || len(browse["list"].([]any)) != 1 {
				t.Fatal("root listing", browse, err)
			}
			if err := service.Mount(saved.ID); err != nil {
				t.Fatal("read-only mount failed", err)
			}
			report, err := service.CheckConnections([]string{saved.ID})
			if err != nil || len(report) != 1 || report[0].Mount != "已挂载" || report[0].State != "success" {
				t.Fatal("mount ownership or remote check", report, err)
			}
			blob, err := os.ReadFile(saved.Drive + `\test.txt`)
			if err != nil || !bytes.Equal(blob, payload) {
				t.Fatal("mounted bytes differ", err)
			}
			if err := os.WriteFile(saved.Drive+`\do-not-create.txt`, payload, 0600); err == nil {
				t.Fatal("mounted drive accepted write")
			}
			if err := service.Unmount(saved.ID); err != nil {
				t.Fatal("unmount failed", err)
			}
			if _, err := os.Stat(filepath.Join(contentRoot, "do-not-create.txt")); !os.IsNotExist(err) {
				t.Fatal("remote fixture altered", err)
			}
		})
	}
}

func TestMultiProviderEngineConfiguration(t *testing.T) {
	service := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) == 0 {
		t.Fatal("no test drive available", err)
	}
	for _, fixture := range []struct {
		kind, url, user, backend, provider string
	}{
		{"mega", "", "fixture@example.invalid", "mega", ""},
		{"tencent", "https://cos.ap-guangzhou.myqcloud.com/fixture-1234567890", "fixture-id", "s3", "TencentCOS"},
		{"r2", "https://0123456789abcdef0123456789abcdef.r2.cloudflarestorage.com/fixture-bucket", "fixture-id", "s3", "Cloudflare"},
	} {
		t.Run(fixture.kind, func(t *testing.T) {
			// Saving a remote registers local in-memory configuration only.
			// These credentials never leave the loopback engine API.
			p, err := service.Save(Profile{Name: fixture.kind, Provider: fixture.kind, URL: fixture.url, User: fixture.user, Password: "synthetic-not-a-real-password", Drive: drives[0]})
			if err != nil || p.Password != "" {
				t.Fatal("save did not produce a redacted profile", err)
			}
			config, err := service.call("config/get", map[string]any{"name": p.ID})
			if err != nil || config["type"] != fixture.backend {
				t.Fatal("engine did not retain the intended backend", err)
			}
			if fixture.provider != "" && (config["provider"] != fixture.provider || config["env_auth"] != "false") {
				t.Fatal("engine did not retain the intended S3 options")
			}
			if err := service.Delete(p.ID); err != nil {
				t.Fatal("could not remove isolated test connection", err)
			}
		})
	}
}

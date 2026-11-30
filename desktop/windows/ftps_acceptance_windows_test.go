package desktop

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestFTPSReadOnlyMounts(t *testing.T) {
	server := os.Getenv("WEBDAVMOUNT_FTPS_SERVER_FIXTURE")
	if server == "" {
		t.Skip("requires isolated FTPS server fixture and WinFsp")
	}
	const filename = "资料.txt"
	payload := []byte("isolated FTPS read-only file\n")
	for _, scheme := range []string{"ftps", "ftpes"} {
		t.Run(scheme, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, filename), payload, 0600); err != nil {
				t.Fatal(err)
			}
			cert, key := ftpsFixtureCertificate(t)
			addr := startFTPSFixture(t, server, scheme, root, cert, key)
			drives, err := connectionCopyDrives(nil)
			if err != nil || len(drives) == 0 {
				t.Fatal("no free drive for isolated FTPS mount", err)
			}
			input := Profile{Provider: "ftp", Name: "FTPS fixture", URL: scheme + "://" + addr,
				User: "fixtureuser", Password: "fixturepass", Drive: drives[0]}
			if !t.Run("reject-untrusted", func(t *testing.T) {
				s := migrationTestDesktop(t)
				p, err := s.Save(input)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.Browse(p.ID, ""); diagnosticCategory(err) != "tls_certificate" {
					t.Fatal("expected untrusted certificate to be rejected and classified", err)
				}
			}) {
				return
			}
			t.Run("trusted-read-only", func(t *testing.T) {
				s := migrationTestDesktop(t)
				p, err := s.Save(input)
				if err != nil || p.Password != "" {
					t.Fatal("profile save or credential redaction failed", err)
				}
				// Trust the certificate only in this isolated in-memory remote.
				if _, err := s.call("config/update", map[string]any{"name": p.ID,
					"parameters": map[string]string{"override.ca_cert": cert}, "opt": map[string]bool{"nonInteractive": true}}); err != nil {
					t.Fatal("could not set isolated CA", err)
				}
				listing, err := s.Browse(p.ID, "")
				if err != nil {
					t.Fatal("trusted FTPS directory read failed", err)
				}
				items, ok := listing["list"].([]any)
				if !ok || len(items) != 1 || items[0].(map[string]any)["Name"] != filename {
					t.Fatal("unexpected FTPS listing", listing)
				}
				if err := s.Mount(p.ID); err != nil {
					t.Fatal("FTPS mount failed", err)
				}
				contents, err := os.ReadFile(p.Drive + `\` + filename)
				if err != nil || !bytes.Equal(contents, payload) {
					t.Fatal("mounted content mismatch", err)
				}
				if err := os.WriteFile(p.Drive+`\write-should-fail.txt`, payload, 0600); err == nil {
					t.Fatal("mount permitted writing")
				}
				if err := s.Unmount(p.ID); err != nil {
					t.Fatal("FTPS unmount failed", err)
				}
				contents, err = os.ReadFile(filepath.Join(root, filename))
				if err != nil || !bytes.Equal(contents, payload) {
					t.Fatal("remote content changed", err)
				}
				if _, err := os.Stat(filepath.Join(root, "write-should-fail.txt")); !os.IsNotExist(err) {
					t.Fatal("read-only mount modified the fixture", err)
				}
			})
		})
	}
}

func ftpsFixtureCertificate(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "certificate.pem"), filepath.Join(dir, "private.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func startFTPSFixture(t *testing.T, engine, scheme, root, certificate, key string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	cmd := exec.Command(engine, "serve", "ftp", root, "--addr", addr,
		"--cert", certificate, "--key", key, "--user", "fixtureuser", "--pass", "fixturepass", "--config", "", "--log-level", "INFO")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "WD_FTPS_FIXTURE_MODE="+scheme)
	var output bytes.Buffer
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		trace := output.String()
		if t.Failed() {
			t.Logf("Local FTP server trace:\n%s", trace)
			return
		}
		if strings.Contains(trace, "> AUTH TLS") != (scheme == "ftpes") ||
			!strings.Contains(trace, "> PBSZ 0") || !strings.Contains(trace, "> PROT P") || !strings.Contains(trace, "> RETR ") {
			t.Error("server did not observe the expected TLS negotiation and protected read")
		}
		if strings.Contains(trace, "> STOR ") {
			t.Error("a write reached the FTP server")
		}
	})
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(30 * time.Millisecond) {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err == nil {
			conn.Close()
			return addr
		}
	}
	t.Fatal("FTPS fixture did not start")
	return ""
}

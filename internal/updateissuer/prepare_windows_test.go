package updateissuer

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

func fixture(t *testing.T) (Config, time.Time) {
	t.Helper()
	root := t.TempDir()
	key := filepath.Join(root, "update.key")
	if _, e := Init(key, "update-test-v1"); e != nil {
		t.Fatal(e)
	}
	p, e := PublicHex(key)
	if e != nil {
		t.Fatal(e)
	}
	c := Config{BaseURL: "https://webdavmount.salanghe.com", Version: "0.24.1", KeyPath: key, PublicKeyHex: p["publicKeyHex"], ValidDays: 90}
	for i, p := range []*string{&c.Installer, &c.Portable, &c.Sources} {
		*p = filepath.Join(root, []string{"WebDAVMount-0.24.1-setup.exe", "WebDAVMount-0.24.1-windows-amd64.zip", "WebDAVMount-0.24.1-reviewed-dependency-sources.zip"}[i])
		if e = os.WriteFile(*p, []byte("synthetic release artifact, never executed"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return c, time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
}

func TestPrepareEndToEnd(t *testing.T) {
	c, now := fixture(t)
	output := filepath.Join(t.TempDir(), "upload")
	encrypted, _ := os.ReadFile(c.KeyPath)
	if e := Prepare(c, output, now); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(filepath.Join(output, "webdavmount", "stable", "latest.json"))
	if e != nil {
		t.Fatal(e)
	}
	pub, _ := hex.DecodeString(c.PublicKeyHex)
	policy := updatefeed.Policy{Product: "WebDAVMount", CurrentVersion: "0.24.0", PublicKey: ed25519.PublicKey(pub), AllowedHosts: []string{"webdavmount.salanghe.com"}, MaxBytes: 256 << 20, Now: now}
	m, e := updatefeed.Verify(data, policy)
	if e != nil {
		t.Fatal(e)
	}
	if m.URL != "https://webdavmount.salanghe.com/webdavmount/releases/0.24.1/WebDAVMount-0.24.1-setup.exe" {
		t.Fatal(m.URL)
	}
	body, e := os.Open(filepath.Join(output, "webdavmount", "releases", "0.24.1", "WebDAVMount-0.24.1-setup.exe"))
	if e != nil {
		t.Fatal(e)
	}
	e = updatefeed.CheckArtifact(body, m)
	body.Close()
	if e != nil {
		t.Fatal(e)
	}
	policy.Now = now.Add(90 * 24 * time.Hour)
	if _, e = updatefeed.Verify(data, policy); e == nil {
		t.Fatal("expired accepted")
	}
	if e = Prepare(c, output, now); e == nil {
		t.Fatal("output overwritten")
	}
	after, _ := os.ReadFile(c.KeyPath)
	if !bytes.Equal(after, encrypted) {
		t.Fatal("private record changed")
	}
	if _, e = Init(c.KeyPath, "replacement"); e == nil {
		t.Fatal("key overwritten")
	}
	// Every public output must be one of the eight expected files, without keys or local paths.
	count := 0
	e = filepath.WalkDir(output, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		count++
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if bytes.Contains(b, encrypted) || strings.Contains(string(b), c.KeyPath) || strings.Contains(string(b), "\"private\"") {
			t.Error("private information in upload")
		}
		return nil
	})
	if e != nil || count != 5 {
		t.Fatal(count, e)
	}
}

func TestPrepareMountBridgeKeepsLegacyUpdateURL(t *testing.T) {
	c, now := fixture(t)
	c.BaseURL, c.Channel, c.Version = "https://github.com/makessr/WebDAVMount", "stable-v2", "0.72.8"
	c.LegacyAlias = true
	prefix := "MountBridge-" + c.Version
	for i, path := range []*string{&c.Installer, &c.Portable, &c.Sources} {
		name := prefix + []string{"-setup.exe", "-windows-amd64.zip", "-reviewed-dependency-sources.zip"}[i]
		target := filepath.Join(filepath.Dir(*path), name)
		if err := os.Rename(*path, target); err != nil {
			t.Fatal(err)
		}
		*path = target
	}
	output := filepath.Join(t.TempDir(), "upload")
	if err := Prepare(c, output, now); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(output, "webdavmount", "releases", c.Version)
	old, err := os.ReadFile(filepath.Join(release, "WebDAVMount-0.72.8-setup.exe"))
	if err != nil {
		t.Fatal(err)
	}
	branded, err := os.ReadFile(filepath.Join(release, prefix+"-setup.exe"))
	if err != nil || !bytes.Equal(old, branded) {
		t.Fatalf("branded and legacy installers differ: %v", err)
	}
	envelope, err := os.ReadFile(filepath.Join(output, "webdavmount", c.Channel, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _ := hex.DecodeString(c.PublicKeyHex)
	policy := updatefeed.Policy{Product: "WebDAVMount", CurrentVersion: "0.72.7", PublicKey: ed25519.PublicKey(publicKey), AllowedHosts: []string{"github.com"}, GitHubRepository: "makessr/WebDAVMount", MaxBytes: 256 << 20, Now: now}
	manifest, err := updatefeed.Verify(envelope, policy)
	if err != nil || !strings.HasSuffix(manifest.URL, "/WebDAVMount-0.72.8-setup.exe") {
		t.Fatalf("legacy client cannot accept the branded transition: %+v, %v", manifest, err)
	}
}

func TestPrepareStableV3PublishesMountBridgeProduct(t *testing.T) {
	c, now := fixture(t)
	c.BaseURL, c.Channel, c.Version = "https://github.com/makessr/WebDAVMount", "stable-v3", "0.73.0"
	c.LegacyAlias = true
	for i, artifact := range []*string{&c.Installer, &c.Portable, &c.Sources} {
		name := "MountBridge-0.73.0" + []string{"-setup.exe", "-windows-amd64.zip", "-reviewed-dependency-sources.zip"}[i]
		target := filepath.Join(filepath.Dir(*artifact), name)
		if err := os.Rename(*artifact, target); err != nil {
			t.Fatal(err)
		}
		*artifact = target
	}
	output := filepath.Join(t.TempDir(), "upload")
	if err := Prepare(c, output, now); err != nil {
		t.Fatal(err)
	}
	envelope, err := os.ReadFile(filepath.Join(output, "webdavmount", "stable-v3", "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _ := hex.DecodeString(c.PublicKeyHex)
	policy := updatefeed.Policy{Product: "MountBridge", CurrentVersion: "0.72.9", PublicKey: ed25519.PublicKey(publicKey), AllowedHosts: []string{"github.com"}, GitHubRepository: "makessr/WebDAVMount", MaxBytes: 256 << 20, Now: now}
	manifest, err := updatefeed.Verify(envelope, policy)
	if err != nil || !strings.HasSuffix(manifest.URL, "/v0.73.0/MountBridge-0.73.0-setup.exe") {
		t.Fatalf("unexpected stable-v3 manifest: %+v, %v", manifest, err)
	}
	release := filepath.Join(output, "webdavmount", "releases", "0.73.0")
	for _, name := range []string{"MountBridge-0.73.0-setup.exe", "WebDAVMount-0.73.0-setup.exe"} {
		if _, err := os.Stat(filepath.Join(release, name)); err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
	}
}

func TestPrepareStableV3ShipsProductNameOnly(t *testing.T) {
	c, now := fixture(t)
	c.BaseURL, c.Channel, c.Version = "https://github.com/makessr/WebDAVMount", "stable-v3", "0.73.1"
	for i, artifact := range []*string{&c.Installer, &c.Portable, &c.Sources} {
		name := "MountBridge-0.73.1" + []string{"-setup.exe", "-windows-amd64.zip", "-reviewed-dependency-sources.zip"}[i]
		target := filepath.Join(filepath.Dir(*artifact), name)
		if err := os.Rename(*artifact, target); err != nil {
			t.Fatal(err)
		}
		*artifact = target
	}
	output := filepath.Join(t.TempDir(), "upload")
	if err := Prepare(c, output, now); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(output, "webdavmount", "releases", "0.73.1")
	entries, err := os.ReadDir(release)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "WebDAVMount-") {
			t.Fatalf("unexpected legacy artifact %s", entry.Name())
		}
	}
	sums, err := os.ReadFile(filepath.Join(release, "SHA256SUMS.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Split(strings.TrimSpace(string(sums)), "\n")); n != 3 {
		t.Fatalf("unexpected checksum lines: %d", n)
	}
}

func TestPrepareRefusesProductChannelMismatch(t *testing.T) {
	c, _ := fixture(t)
	c.BaseURL, c.Channel, c.Product = "https://github.com/makessr/WebDAVMount", "stable-v3", "WebDAVMount"
	if _, err := ValidateConfig(c); err == nil {
		t.Fatal("stable-v3 accepted the legacy product")
	}
	c.Channel, c.Product = "stable-v2", "MountBridge"
	if _, err := ValidateConfig(c); err == nil {
		t.Fatal("stable-v2 accepted the new product")
	}
	c.Channel, c.Product, c.Architecture = "stable-v3", "", "arm64"
	if _, err := ValidateConfig(c); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareGitHubARM64(t *testing.T) {
	c, now := fixture(t)
	c.Architecture = "arm64"
	if _, err := ValidateConfig(c); err == nil {
		t.Fatal("ARM64 accepted the legacy feed origin")
	}
	c.BaseURL, c.Channel = "https://github.com/makessr/WebDAVMount", "stable-v2"
	for i, artifact := range []*string{&c.Installer, &c.Portable, &c.Sources} {
		name := "WebDAVMount-0.24.1" + []string{"-arm64-setup.exe", "-windows-arm64.zip", "-arm64-reviewed-dependency-sources.zip"}[i]
		path := filepath.Join(filepath.Dir(*artifact), name)
		if err := os.Rename(*artifact, path); err != nil {
			t.Fatal(err)
		}
		*artifact = path
	}
	output := filepath.Join(t.TempDir(), "upload")
	if err := Prepare(c, output, now); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(output, "webdavmount", c.Channel, "latest-arm64.json"))
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := hex.DecodeString(c.PublicKeyHex)
	policy := updatefeed.Policy{Product: "WebDAVMount", CurrentVersion: "0.24.0", PublicKey: ed25519.PublicKey(pub), AllowedHosts: []string{"github.com"}, GitHubRepository: "makessr/WebDAVMount", GitHubArchitecture: "arm64", MaxBytes: 256 << 20, Now: now}
	manifest, err := updatefeed.Verify(data, policy)
	if err != nil || manifest.URL != c.BaseURL+"/releases/download/v0.24.1/WebDAVMount-0.24.1-arm64-setup.exe" {
		t.Fatalf("unexpected ARM64 manifest: %+v, %v", manifest, err)
	}
	release := filepath.Join(output, "webdavmount", "releases", c.Version)
	sums, err := os.ReadFile(filepath.Join(release, "SHA256SUMS-arm64.txt"))
	if err != nil || !strings.Contains(string(sums), manifest.SHA256+"  "+filepath.Base(c.Installer)) {
		t.Fatalf("ARM64 installer missing in checksum index: %v", err)
	}
	if _, err := os.Stat(filepath.Join(release, "SHA256SUMS.txt")); !os.IsNotExist(err) {
		t.Fatalf("ARM64 generated the AMD64 checksum index: %v", err)
	}
	policy.GitHubArchitecture = "amd64"
	if _, err := updatefeed.Verify(data, policy); err == nil {
		t.Fatal("AMD64 accepted the ARM64 manifest")
	}
}

func TestPrepareRefusesWrongTrustOrInputs(t *testing.T) {
	c, now := fixture(t)
	cases := map[string]func(*Config){
		"same input for installer and sources": func(c *Config) { c.Installer = c.Sources },
		"version and artifact mismatch":        func(c *Config) { c.Version = "0.24.2" },
		"wrong key":                            func(c *Config) { c.PublicKeyHex = strings.Repeat("00", 32) },
		"HTTP":                                 func(c *Config) { c.BaseURL = "http://webdavmount.salanghe.com" },
		"query":                                func(c *Config) { c.BaseURL += "?secret=invalid" },
		"path":                                 func(c *Config) { c.BaseURL += "/webdavmount" },
		"downgrade format":                     func(c *Config) { c.Version = "00.24.1" },
		"zero version":                         func(c *Config) { c.Version = "0.0.0" },
		"expiry":                               func(c *Config) { c.ValidDays = 0 },
		"missing sources":                      func(c *Config) { c.Sources = filepath.Join(t.TempDir(), "missing.zip") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			v := c
			mutate(&v)
			out := filepath.Join(t.TempDir(), "upload")
			if e := Prepare(v, out, now); e == nil {
				t.Fatal("accepted")
			}
			if _, e := os.Stat(out); !os.IsNotExist(e) {
				t.Fatal("failed output published")
			}
		})
	}
}

func TestConfigRelativePathsAndStrictDecode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if e := os.WriteFile(path, []byte(`{"installer":"../setup.exe","portable":"portable.zip","sources":"sources.zip"}`), 0600); e != nil {
		t.Fatal(e)
	}
	c, e := ReadConfig(path)
	if e != nil || c.Installer != filepath.Join(filepath.Dir(dir), "setup.exe") || c.Portable != filepath.Join(dir, "portable.zip") {
		t.Fatal(c, e)
	}
	for _, data := range []string{`{"unknown":1}`, `{} {}`, `{"installer":"x"}`} {
		os.WriteFile(path, []byte(data), 0600)
		if _, e = ReadConfig(path); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
}

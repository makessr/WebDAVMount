package updateissuer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"webdavmount/internal/updatefeed"
)

// Config contains operator settings only. No private key bytes are accepted.
type Config struct {
	BaseURL      string `json:"baseURL"`
	Version      string `json:"version"`
	Channel      string `json:"channel,omitempty"`
	Architecture string `json:"architecture,omitempty"`
	Product      string `json:"product,omitempty"`
	// LegacyAlias also emits a byte-identical copy under the other product
	// name. The migration release needs it for clients that hard-code the old
	// filename; later releases leave it off.
	LegacyAlias  bool   `json:"legacyAlias,omitempty"`
	KeyPath      string `json:"keyPath"`
	PublicKeyHex string `json:"publicKeyHex"`
	Installer    string `json:"installer"`
	Portable     string `json:"portable"`
	Sources      string `json:"sources"`
	ValidDays    int    `json:"validDays"`
}

func ReadConfig(path string) (Config, error) {
	var c Config
	if err := safePath(path); err != nil {
		return c, err
	}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return c, errors.New("config too large")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, errors.New("invalid config")
	}
	if d.Decode(new(any)) != io.EOF {
		return c, errors.New("trailing config data")
	}
	// Relative artifact paths are resolved against this config, not the shell cwd.
	for _, p := range []*string{&c.Installer, &c.Portable, &c.Sources} {
		if *p == "" {
			return c, errors.New("all three release artifacts are required")
		}
		if !filepath.IsAbs(*p) {
			*p = filepath.Join(filepath.Dir(path), *p)
		}
	}
	return c, nil
}

// ProductName returns the manifest product implied by the channel. The legacy
// channels keep the product installed clients compare against; stable-v3 is the
// channel for clients that were compiled with the MountBridge product.
func (c Config) ProductName() string {
	if c.Product != "" {
		return c.Product
	}
	if c.Channel == "stable-v3" {
		return "MountBridge"
	}
	return "WebDAVMount"
}

func ValidateConfig(c Config) (*url.URL, error) {
	u, e := url.Parse(c.BaseURL)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(c.BaseURL, "#") || u.Port() != "" && u.Port() != "443" {
		return nil, errors.New("baseURL must be an HTTPS origin without path, credentials or query")
	}
	switch c.Architecture {
	case "", "amd64":
	case "arm64":
		if !strings.EqualFold(u.Hostname(), "github.com") {
			return nil, errors.New("arm64 requires a GitHub update channel")
		}
	default:
		return nil, errors.New("unsupported installer architecture")
	}
	if strings.EqualFold(u.Hostname(), "github.com") {
		if (c.Channel != "stable-v2" && c.Channel != "stable-v3") || !regexp.MustCompile(`^/[A-Za-z0-9-]+/[A-Za-z0-9_.-]+/?$`).MatchString(u.EscapedPath()) {
			return nil, errors.New("GitHub baseURL must point to a repository and use a GitHub update channel")
		}
	} else if u.Path != "" && u.Path != "/" {
		return nil, errors.New("baseURL must be an HTTPS origin or GitHub repository")
	}
	if !regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`).MatchString(c.Version) || c.Version == "0.0.0" {
		return nil, errors.New("invalid release version")
	}
	if c.ValidDays < 1 || c.ValidDays > 365 {
		return nil, errors.New("validDays must be 1..365")
	}
	if c.Channel != "" && c.Channel != "stable" && c.Channel != "stable-v2" && c.Channel != "stable-v3" {
		return nil, errors.New("unsupported update channel")
	}
	switch product := c.ProductName(); {
	case product != "WebDAVMount" && product != "MountBridge":
		return nil, errors.New("unsupported product")
	case c.Channel == "stable-v3" && product != "MountBridge":
		return nil, errors.New("stable-v3 requires the MountBridge product")
	case c.Channel != "stable-v3" && product != "WebDAVMount":
		return nil, errors.New("legacy channels require the WebDAVMount product")
	}
	pub, e := hex.DecodeString(c.PublicKeyHex)
	if e != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid pinned public key")
	}
	return u, nil
}

func copyArtifact(source, destination string, max int64) (int64, string, error) {
	if e := safePath(source); e != nil {
		return 0, "", e
	}
	f, e := os.Open(source)
	if e != nil {
		return 0, "", e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > max {
		return 0, "", errors.New("invalid artifact size or type")
	}
	out, e := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return 0, "", e
	}
	h := sha256.New()
	n, a := io.Copy(io.MultiWriter(out, h), io.LimitReader(f, max+1))
	b := out.Sync()
	d := out.Close()
	if a != nil || b != nil || d != nil || n != info.Size() {
		return 0, "", errors.New("artifact copy failed or changed size")
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// Prepare creates a fresh upload tree; never uploads or executes any artifact.
// A failure leaves a directory ending in .partial, which must not be uploaded.
func Prepare(c Config, output string, now time.Time) error {
	u, e := ValidateConfig(c)
	if e != nil {
		return e
	}
	product := c.ProductName()
	legacy := "MountBridge"
	if product == legacy {
		legacy = "WebDAVMount"
	}
	prefix := product + "-" + c.Version
	installer := prefix + "-setup.exe"
	portable := prefix + "-windows-amd64.zip"
	sources := prefix + "-reviewed-dependency-sources.zip"
	manifestName := "latest.json"
	sumsName := "SHA256SUMS.txt"
	if c.Architecture == "arm64" {
		installer = prefix + "-arm64-setup.exe"
		portable = prefix + "-windows-arm64.zip"
		sources = prefix + "-arm64-reviewed-dependency-sources.zip"
		manifestName = "latest-arm64.json"
		sumsName = "SHA256SUMS-arm64.txt"
	}
	// Clients compiled before the product rename still require the legacy
	// filename in the download URL, so the migration release carries both
	// names. Later releases set no legacyAlias and ship the product name only.
	alias := func(name string) string {
		return legacy + "-" + strings.TrimPrefix(name, product+"-")
	}
	type artifact struct {
		source, name, alias string
		max                 int64
	}
	items := []artifact{
		{c.Installer, installer, alias(installer), 256 << 20},
		{c.Portable, portable, alias(portable), 2 << 30},
		{c.Sources, sources, alias(sources), 2 << 30},
	}
	for _, item := range items {
		base := filepath.Base(item.source)
		if base != item.name && !(c.LegacyAlias && base == item.alias) {
			return errors.New("artifact filename does not match release version")
		}
		if strings.EqualFold(filepath.Clean(item.source), filepath.Clean(c.KeyPath)) {
			return errors.New("artifact filename does not match release version")
		}
	}
	if now.IsZero() {
		return errors.New("current time required")
	}
	record, e := load(c.KeyPath)
	if e != nil {
		return e
	}
	defer clear(record.Private)
	priv := ed25519.PrivateKey(record.Private)
	pub := priv.Public().(ed25519.PublicKey)
	expected, _ := hex.DecodeString(c.PublicKeyHex)
	if !bytes.Equal(pub, expected) {
		return errors.New("key does not match configured public key")
	}
	if e = safePath(output); e != nil {
		return e
	}
	if _, e = os.Lstat(output); !os.IsNotExist(e) {
		return errors.New("output already exists or is unavailable")
	}
	stage := output + ".partial"
	if e = os.Mkdir(stage, 0700); e != nil {
		return e
	}
	release := filepath.Join(stage, "webdavmount", "releases", c.Version)
	channel := c.Channel
	if channel == "" {
		channel = "stable"
	}
	stable := filepath.Join(stage, "webdavmount", channel)
	if e = os.MkdirAll(release, 0700); e != nil {
		return e
	}
	if e = os.MkdirAll(stable, 0700); e != nil {
		return e
	}
	var size int64
	var sum string
	var sums []string
	for i, item := range items {
		n, h, err := copyArtifact(item.source, filepath.Join(release, item.name), item.max)
		if err != nil {
			return fmt.Errorf("artifact %d: %w", i+1, err)
		}
		sums = append(sums, h+"  "+item.name)
		if c.LegacyAlias {
			aliasName := legacy + "-" + strings.TrimPrefix(item.name, product+"-")
			aliasSize, aliasHash, aliasErr := copyArtifact(filepath.Join(release, item.name), filepath.Join(release, aliasName), item.max)
			if aliasErr != nil || aliasSize != n || aliasHash != h {
				return errors.New("failed to verify compatible release artifact")
			}
			sums = append(sums, h+"  "+aliasName)
		}
		if i == 0 {
			size, sum = n, h
		}
	}
	base := strings.TrimRight(c.BaseURL, "/")
	downloadURL := base + "/webdavmount/releases/" + c.Version + "/" + installer
	repository := ""
	if strings.EqualFold(u.Hostname(), "github.com") {
		repository = strings.Trim(u.Path, "/")
		downloadURL = base + "/releases/download/v" + c.Version + "/" + installer
	}
	m := updatefeed.Manifest{Product: product, Version: c.Version, URL: downloadURL, Size: size, SHA256: sum, Expires: now.UTC().Add(time.Duration(c.ValidDays) * 24 * time.Hour).Truncate(time.Second).Format(time.RFC3339)}
	payload, e := json.Marshal(m)
	if e != nil {
		return e
	}
	envelope, e := json.MarshalIndent(updatefeed.Envelope{Payload: payload, Signature: ed25519.Sign(priv, append([]byte("WebDAVMount/update-feed/v1\x00"), payload...))}, "", "  ")
	if e != nil {
		return e
	}
	policy := updatefeed.Policy{Product: m.Product, CurrentVersion: "0.0.0", PublicKey: pub, AllowedHosts: []string{u.Hostname()}, GitHubRepository: repository, GitHubArchitecture: c.Architecture, MaxBytes: 256 << 20, Now: now}
	verified, e := updatefeed.Verify(envelope, policy)
	if e != nil {
		return errors.New("generated feed failed client verification")
	}
	f, e := os.Open(filepath.Join(release, installer))
	if e != nil {
		return e
	}
	e = updatefeed.CheckArtifact(f, verified)
	f.Close()
	if e != nil {
		return e
	}
	if e = writeNew(filepath.Join(release, sumsName), []byte(strings.Join(sums, "\n")+"\n")); e != nil {
		return e
	}
	if e = writeNew(filepath.Join(stable, manifestName), envelope); e != nil {
		return e
	}
	// Only uploadable objects are present: no keys, config, tools or local paths.
	return os.Rename(stage, output)
}

// PublicHex returns public metadata in a format suitable for client policy.
func PublicHex(path string) (map[string]string, error) {
	p, e := Public(path)
	if e != nil {
		return nil, e
	}
	pub, e := base64.StdEncoding.DecodeString(p.PublicKey)
	if e != nil {
		return nil, e
	}
	return map[string]string{"keyId": p.KeyID, "publicKeyHex": hex.EncodeToString(pub)}, nil
}

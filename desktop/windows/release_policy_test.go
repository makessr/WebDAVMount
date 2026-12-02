package desktop

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"runtime"
	"testing"
)

func TestCompiledUpdateTrustIsIndependentAndFixed(t *testing.T) {
	p := compiledUpdatePolicy()
	if runtime.GOARCH != "amd64" {
		if p != nil {
			t.Fatal("wrong architecture must not receive AMD64 installer")
		}
		return
	}
	if p == nil || p.FeedURL != "https://github.com/makessr/WebDAVMount/releases/download/stable-v3/latest.json" || len(p.Policy.PublicKey) != ed25519.PublicKeySize || p.Policy.Product != "MountBridge" || p.Policy.MaxBytes != 256<<20 || len(p.Policy.AllowedHosts) != 1 || p.Policy.AllowedHosts[0] != "github.com" || p.Policy.GitHubRepository != "makessr/WebDAVMount" || len(p.MirrorOrigins) != 2 {
		t.Fatal("invalid release trust")
	}
	pub, e := hex.DecodeString(updatePublicKeyHex)
	if e != nil || !bytes.Equal(pub, p.Policy.PublicKey) {
		t.Fatal("public key mismatch")
	}
	// Returned policy is fresh; one caller cannot change subsequent trust roots.
	p.Policy.PublicKey[0] ^= 255
	p.Policy.AllowedHosts[0] = "untrusted.example"
	again := compiledUpdatePolicy()
	if !bytes.Equal(again.Policy.PublicKey, pub) || again.Policy.AllowedHosts[0] != "github.com" {
		t.Fatal("mutable trust shared")
	}
}

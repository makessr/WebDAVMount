package desktop

import (
	"crypto/ed25519"
	"encoding/hex"
	"runtime"
	"webdavmount/internal/updatefeed"
)

// Only the independent update verification key is compiled in. Operator key
// material remains outside the project, protected by current-user Windows DPAPI.
const updatePublicKeyHex = "9359795949700eedaf5233968777b4efaccb5c076ed0138c43e776d7813d9303"
const updateGitHubFeedBase = "https://github.com/makessr/WebDAVMount/releases/download/stable-v2/"

func compiledUpdatePolicy() *DesktopUpdatePolicy {
	return updatePolicyForArchitecture(runtime.GOARCH)
}

func updatePolicyForArchitecture(architecture string) *DesktopUpdatePolicy {
	var manifest string
	switch architecture {
	case "amd64":
		manifest = "latest.json"
	case "arm64":
		manifest = "latest-arm64.json"
	default:
		return nil
	}
	publicKey, err := hex.DecodeString(updatePublicKeyHex)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return nil
	}
	return &DesktopUpdatePolicy{
		FeedURL:       updateGitHubFeedBase + manifest,
		MirrorOrigins: []string{"https://gh-proxy.com", "https://ghproxy.net"},
		Policy: updatefeed.Policy{
			Product:            "WebDAVMount",
			PublicKey:          ed25519.PublicKey(publicKey),
			AllowedHosts:       []string{"github.com"},
			GitHubRepository:   "makessr/WebDAVMount",
			GitHubArchitecture: architecture,
			MaxBytes:           256 << 20,
		},
	}
}

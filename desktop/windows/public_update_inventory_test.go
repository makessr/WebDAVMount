package desktop

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

func publicUpdateAcceptancePolicy() *DesktopUpdatePolicy {
	if architecture := os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_ARCHITECTURE"); architecture != "" {
		return updatePolicyForArchitecture(architecture)
	}
	return compiledUpdatePolicy()
}

// Opt-in read-only inventory tolerates the publisher still serving an older
// release. It never weakens the real client's downgrade policy or runs installers.
func TestPublicUpdateInventoryAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY") != "1" {
		t.Skip("explicit public inventory required")
	}
	trust := publicUpdateAcceptancePolicy()
	if trust == nil {
		t.Fatal("missing compiled trust")
	}
	verificationVersion := appVersion
	if os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_LEGACY_BRIDGE") == "1" {
		// Public trust used by installed clients before the 0.72.6 rotation.
		// This acceptance mode must never expand the real updater's trust.
		key, err := hex.DecodeString("e191e0150bce3102139085771b8c73dc28a3f38f01a7a03128f9ef625e38bd63")
		if err != nil {
			t.Fatal(err)
		}
		trust.Policy.PublicKey = key
		trust.Policy.AllowedHosts = []string{"webdavmount.salanghe.com"}
		trust.Policy.GitHubRepository = ""
		trust.FeedURL = "https://webdavmount.salanghe.com/webdavmount/stable/latest.json"
		verificationVersion = "0.72.5"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 25 * time.Second, CheckRedirect: updatefeed.CheckReleaseRedirect}
	request := func(method, target string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept-Encoding", "identity")
		return client.Do(req)
	}
	response, err := request(http.MethodGet, trust.FeedURL)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || response.Uncompressed || response.ContentLength > 65536 {
		response.Body.Close()
		t.Fatalf("signed feed HTTP response refused: %d", response.StatusCode)
	}
	envelope, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	response.Body.Close()
	if err != nil || len(envelope) > 65536 {
		t.Fatal("bounded feed read failed")
	}
	policy := trust.Policy
	policy.Now = time.Now()
	policy.CurrentVersion = "0.0.0"
	manifest, err := updatefeed.Verify(envelope, policy)
	if err != nil {
		t.Fatal("public signature, expiry or origin invalid", err)
	}
	currentPolicy := policy
	currentPolicy.CurrentVersion = verificationVersion
	_, currentError := updatefeed.Verify(envelope, currentPolicy)
	installerURL, err := url.Parse(manifest.URL)
	if err != nil {
		t.Fatal(err)
	}
	architecture, suffix := "amd64", ""
	if policy.GitHubArchitecture == "arm64" {
		architecture, suffix = "arm64", "-arm64"
	}
	sumsName := "SHA256SUMS" + suffix + ".txt"
	prefix := manifest.Product + "-" + manifest.Version
	names := []string{prefix + suffix + "-setup.exe", prefix + "-windows-" + architecture + ".zip", prefix + suffix + "-reviewed-dependency-sources.zip", sumsName}
	items := []map[string]any{}
	for _, name := range names {
		target := *installerURL
		target.Path = path.Join(path.Dir(installerURL.Path), name)
		target.RawPath = ""
		target.RawQuery = ""
		target.Fragment = ""
		head, err := request(http.MethodHead, target.String())
		if err != nil {
			t.Fatal("release object HEAD failed", err)
		}
		head.Body.Close()
		if head.StatusCode != 200 || head.ContentLength <= 0 {
			t.Fatal("public release object missing or unknown size", name, head.StatusCode)
		}
		if name == names[0] && (target.String() != manifest.URL || head.ContentLength != manifest.Size) {
			t.Fatal("signed installer size/location mismatch")
		}
		// SHA256SUMS.txt is unversioned in dist; it may belong to a newer
		// staging run and must not be compared to an older published release.
		var local os.FileInfo
		localErr := error(os.ErrNotExist)
		if name != sumsName {
			local, localErr = os.Stat(filepath.Join("dist", name))
		}
		localSizeMatches := localErr == nil && local.Size() == head.ContentLength
		if localErr == nil && !localSizeMatches {
			t.Fatal("public metadata differs from retained local artifact", name)
		}
		items = append(items, map[string]any{"name": name, "url": target.String(), "status": head.StatusCode, "bytes": head.ContentLength, "retainedLocalVersionedArtifactChecked": name != sumsName, "retainedLocalFileExists": localErr == nil, "retainedLocalSizeMatches": localSizeMatches})
	}
	report := map[string]any{"verifiedAt": time.Now().Format(time.RFC3339), "result": "PASS_READ_ONLY_SIGNED_PUBLIC_INVENTORY", "compiledClientVersion": appVersion, "publishedVersion": manifest.Version, "feedExpires": manifest.Expires, "sameVersionAsClient": manifest.Version == appVersion, "currentClientPolicyAcceptsFeed": currentError == nil, "signatureExpiryAndOriginVerified": true, "installerSHA256FromSignedManifest": manifest.SHA256, "objects": items, "installerExecuted": false, "uploaded": false, "credentialsUsed": false, "fullPublicArtifactBodyHashed": false, "crossVersionInstalledUpgradeVerified": false}
	report["feedURL"] = trust.FeedURL
	report["architecture"] = architecture
	report["verificationClientVersion"] = verificationVersion
	report["sameVersionAsClient"] = manifest.Version == verificationVersion
	target := os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY_REPORT")
	if target == "" {
		target = filepath.Join("testdata", fmt.Sprintf("public-update-inventory-%d.json", time.Now().UnixNano()))
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatal("report write failed")
	}
	t.Log("report:", target)
}

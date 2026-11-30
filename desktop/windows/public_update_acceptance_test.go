package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

// Explicitly opted-in public acceptance uses the compiled update routes and a
// temporary download without profile credentials or installer execution.
func TestPublicUpdateAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_ACCEPTANCE") != "1" {
		t.Skip("explicit public update acceptance required")
	}
	s := &DesktopService{dir: t.TempDir(), updatePolicy: compiledUpdatePolicy()}
	state, e := s.CheckForUpdates()
	if e != nil || state.State != "current" {
		t.Fatal("public same-version check", state, e)
	}
	report := map[string]any{"status": "PASS_PUBLIC_UPDATE_CHECK", "version": appVersion, "sameVersionState": state.State, "installerExecuted": false, "credentialsUsed": false}
	if os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_DOWNLOAD") == "1" {
		trust, client := s.updateTrust()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		// A lower-version policy exercises the real downloader without changing or
		// publishing a fake newer release. This does not run the old client binary.
		policy := trust.Policy
		policy.CurrentVersion = "0.24.0"
		var envelope []byte
		for _, address := range updatefeed.RoutedURLs(trust.FeedURL, trust.MirrorOrigins) {
			requestCtx, cancelRequest := context.WithTimeout(ctx, 8*time.Second)
			data, message := fetchUpdateEnvelope(requestCtx, client, address)
			cancelRequest()
			if message == "" {
				m, verifyErr := updatefeed.Verify(data, policy)
				if verifyErr == nil && m.Version == appVersion {
					envelope = data
					break
				}
			}
		}
		if envelope == nil {
			t.Fatal("no public route returned the expected signed feed")
		}
		destination := filepath.Join(t.TempDir(), "verified-update.exe")
		started := time.Now()
		m, e := updatefeed.DownloadResumable(ctx, envelope, policy, client, destination, updatefeed.TransferOptions{
			CacheDirectory: t.TempDir(), MirrorOrigins: trust.MirrorOrigins, Connections: 4,
		}, nil)
		if e != nil {
			t.Fatal("public installer verified download", e)
		}
		if m.Version != appVersion {
			t.Fatal("unexpected public release version")
		}
		report["status"] = "PASS_PUBLIC_UPDATE_CHECK_AND_VERIFIED_DOWNLOAD"
		report["installerBytes"] = m.Size
		report["installerSHA256"] = m.SHA256
		report["downloadSeconds"] = time.Since(started).Seconds()
	}
	data, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join("testdata", fmt.Sprintf("public-update-%d.json", time.Now().UnixNano()))
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.Write(data)
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		t.Fatal(e, closeErr)
	}
	t.Log("report:", path)
}

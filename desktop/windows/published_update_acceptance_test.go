package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

// Opt-in uses the real publisher's signed output and compiled public key.
// HTTPS responses are supplied locally; no network or installer execution.
func TestPublishedUpdateAcceptance(t *testing.T) {
	root := os.Getenv("WEBDAVMOUNT_PUBLISHED_UPDATE_DIR")
	if root == "" {
		t.Skip("set WEBDAVMOUNT_PUBLISHED_UPDATE_DIR to a successful upload directory")
	}
	trust := compiledUpdatePolicy()
	if trust == nil {
		t.Fatal("missing compiled update trust")
	}
	trust.MirrorOrigins = nil
	feed, e := url.Parse(trust.FeedURL)
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(filepath.Join(root, "webdavmount", path.Base(path.Dir(feed.Path)), path.Base(feed.Path)))
	if e != nil {
		t.Fatal(e)
	}
	policy := trust.Policy
	policy.Now = time.Now()
	policy.CurrentVersion = "0.0.0"
	m, e := updatefeed.Verify(data, policy)
	if e != nil {
		t.Fatal(e)
	}
	if m.Version != appVersion {
		t.Fatal("published version differs from client")
	}
	suffix := "-setup.exe"
	if trust.Policy.GitHubArchitecture == "arm64" {
		suffix = "-arm64-setup.exe"
	}
	body, e := os.ReadFile(filepath.Join(root, "webdavmount", "releases", m.Version, m.Product+"-"+m.Version+suffix))
	if e != nil {
		t.Fatal(e)
	}
	original := sha256.Sum256(body)
	var requests atomic.Int32
	client := &http.Client{Transport: desktopUpdateTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("credentials sent")
		}
		var b []byte
		switch r.URL.String() {
		case trust.FeedURL:
			b = data
		case m.URL:
			b = body
		default:
			return nil, errors.New("unexpected URL")
		}
		code := 200
		headers := http.Header{}
		if r.URL.String() == m.URL && r.Header.Get("Range") != "" {
			var first, last int64
			if _, e := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last); e != nil || first < 0 || last < first || last >= int64(len(b)) {
				return nil, errors.New("invalid controlled range")
			}
			headers.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, len(b)))
			headers.Set("ETag", `"local-release"`)
			b = b[first : last+1]
			code = 206
		}
		return &http.Response{StatusCode: code, ContentLength: int64(len(b)), Body: io.NopCloser(bytes.NewReader(b)), Header: headers, Request: r}, nil
	})}
	s := &DesktopService{updatePolicy: trust, updateClient: client}
	state, e := s.CheckForUpdates()
	if e != nil || state.State != "current" || requests.Load() != 1 {
		t.Fatal(state, e, requests.Load())
	}
	policy.CurrentVersion = "0.24.0"
	path := filepath.Join(t.TempDir(), "download.exe")
	options := updatefeed.TransferOptions{CacheDirectory: t.TempDir(), Connections: 4}
	if _, e = updatefeed.DownloadResumable(context.Background(), data, policy, client, path, options, nil); e != nil {
		t.Fatal(e)
	}
	downloaded, e := os.ReadFile(path)
	if e != nil || sha256.Sum256(downloaded) != original {
		t.Fatal("download mismatch", e)
	}
	if _, e = updatefeed.DownloadResumable(context.Background(), data, policy, client, path, options, nil); e == nil {
		t.Fatal("existing download overwritten")
	}
	expectedRequests := int32(2)
	if m.Size > updatefeed.TransferChunkSize {
		expectedRequests = 2 + int32((m.Size+updatefeed.TransferChunkSize-1)/updatefeed.TransferChunkSize)
	}
	if requests.Load() != expectedRequests {
		t.Fatal("unexpected network count", requests.Load(), expectedRequests)
	}
	report := map[string]any{"status": "PASS_LOCAL_SIGNED_RELEASE", "version": appVersion, "checks": []string{"real publisher signature matches compiled trust", "same version accepted only after verification", "older version policy accepts higher release", "actual installer download size and SHA256 verified", "existing destination refused before request"}, "network": "controlled local HTTPS transport; no public R2 request", "installerExecuted": false}
	if out := os.Getenv("WEBDAVMOUNT_PUBLISHED_UPDATE_REPORT"); out != "" {
		b, _ := json.MarshalIndent(report, "", "  ")
		f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.Write(b)
		closeErr := f.Close()
		if e != nil || closeErr != nil {
			t.Fatal(e, closeErr)
		}
	}
}

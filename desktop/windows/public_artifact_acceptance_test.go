package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

// Author QA only: independently verify the full public artifact using bounded
// ranges. This is not the production downloader or a claim of a client upgrade.
func TestPublicR2ArtifactIntegrity(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_PUBLIC_ARTIFACT_RANGES") != "1" {
		t.Skip("explicit public artifact QA required")
	}
	trust := compiledUpdatePolicy()
	if trust == nil {
		t.Fatal("missing trust")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: updatefeed.CheckReleaseRedirect}
	req, _ := http.NewRequestWithContext(ctx, "GET", trust.FeedURL, nil)
	req.Header.Set("Accept-Encoding", "identity")
	response, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	if response.StatusCode != 200 || response.Uncompressed || response.ContentLength > 65536 {
		response.Body.Close()
		t.Fatal("feed response rejected")
	}
	envelope, e := io.ReadAll(io.LimitReader(response.Body, 65537))
	response.Body.Close()
	if e != nil || len(envelope) > 65536 {
		t.Fatal("feed read failed", e)
	}
	policy := trust.Policy
	policy.CurrentVersion = "0.0.0"
	policy.Now = time.Now()
	m, e := updatefeed.Verify(envelope, policy)
	if e != nil {
		t.Fatal(e)
	}
	count := 16
	if m.Size < int64(count) {
		count = int(m.Size)
	}
	partSize := (m.Size + int64(count) - 1) / int64(count)
	chunks := make([][]byte, count)
	failures := make(chan error, count)
	var wg sync.WaitGroup
	started := time.Now()
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Separate standard transports permit independent connections without
			// overriding TLS/ALPN protocol negotiation.
			partTransport := http.DefaultTransport.(*http.Transport).Clone()
			defer partTransport.CloseIdleConnections()
			partClient := &http.Client{Transport: partTransport, CheckRedirect: client.CheckRedirect}
			fail := func(e error) { failures <- e; cancel() }
			first := int64(i) * partSize
			last := first + partSize - 1
			if last >= m.Size {
				last = m.Size - 1
			}
			req, e := http.NewRequestWithContext(ctx, "GET", m.URL, nil)
			if e != nil {
				fail(e)
				return
			}
			req.Header.Set("Accept-Encoding", "identity")
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", first, last))
			r, e := partClient.Do(req)
			if e != nil {
				fail(e)
				return
			}
			defer r.Body.Close()
			expectedRange := fmt.Sprintf("bytes %d-%d/%d", first, last, m.Size)
			if r.StatusCode != 206 || r.Uncompressed || r.Header.Get("Content-Range") != expectedRange {
				fail(fmt.Errorf("range %d response rejected", i))
				return
			}
			body, e := io.ReadAll(io.LimitReader(r.Body, last-first+2))
			if e != nil || int64(len(body)) != last-first+1 {
				fail(fmt.Errorf("range %d length rejected: %v", i, e))
				return
			}
			chunks[i] = body
		}(i)
	}
	wg.Wait()
	close(failures)
	for e := range failures {
		t.Error(e)
	}
	if t.Failed() {
		return
	}
	h := sha256.New()
	for _, body := range chunks {
		h.Write(body)
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != m.SHA256 {
		t.Fatal("full public artifact hash mismatch")
	}
	report := map[string]any{"status": "PASS_PUBLIC_ARTIFACT_SHA256", "buildVersion": appVersion, "artifactVersion": m.Version, "bytes": m.Size, "sha256": actual, "durationSeconds": time.Since(started).Seconds(), "transport": "16 bounded ranges with independent standard TLS transports, author QA only", "installerExecuted": false, "singleStreamClientDownloadVerified": false}
	data, _ := json.MarshalIndent(report, "", "  ")
	path := filepath.Join("testdata", fmt.Sprintf("public-artifact-%d.json", time.Now().UnixNano()))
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

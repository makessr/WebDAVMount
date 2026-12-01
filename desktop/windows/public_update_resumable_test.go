package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

type acceptanceTransferConn struct {
	net.Conn
	active *atomic.Int32
	closed atomic.Bool
}

func (c *acceptanceTransferConn) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		c.active.Add(-1)
	}
	return c.Conn.Close()
}

// Explicit author QA uses the current genuine signed public release and the
// same resumable implementation as DesktopService. A lower QA version permits
// verification before publishing this client; it never alters compiled trust.
func TestPublicResumableDownloadAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE") != "1" {
		t.Skip("explicit public resumable downloader acceptance required")
	}
	trust := publicUpdateAcceptancePolicy()
	if trust == nil {
		t.Fatal("compiled trust unavailable")
	}
	_, feedClient := (&DesktopService{updatePolicy: trust}).updateTrust()
	feedClient.Timeout = 30 * time.Second
	feedRequest, e := http.NewRequest(http.MethodGet, trust.FeedURL, nil)
	if e != nil {
		t.Fatal(e)
	}
	feedRequest.Header.Set("Accept-Encoding", "identity")
	response, e := feedClient.Do(feedRequest)
	if e != nil {
		t.Fatal(e)
	}
	if response.StatusCode != 200 || response.Uncompressed || response.ContentLength > 65536 {
		response.Body.Close()
		t.Fatalf("feed response refused: status=%d decompressed=%v length=%d", response.StatusCode, response.Uncompressed, response.ContentLength)
	}
	envelope, e := io.ReadAll(io.LimitReader(response.Body, 65537))
	response.Body.Close()
	if e != nil || len(envelope) > 65536 {
		t.Fatal("feed read refused")
	}
	policy := trust.Policy
	policy.CurrentVersion = "0.0.0"
	policy.Now = time.Now()
	manifest, e := updatefeed.Verify(envelope, policy)
	if e != nil {
		t.Fatal(e)
	}
	reportPath := os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE_REPORT")
	if reportPath == "" {
		reportPath = filepath.Join("testdata", fmt.Sprintf("public-resumable-%d.json", time.Now().UnixNano()))
	}
	cache := filepath.Join(filepath.Dir(reportPath), "resumable-download-cache")
	var active, peak, opened, requests atomic.Int32
	_, productionClient := (&DesktopService{updatePolicy: trust}).updateTrust()
	transport := productionClient.Transport.(*http.Transport).Clone()
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, e := dial(ctx, network, address)
		if e != nil {
			return nil, e
		}
		opened.Add(1)
		current := active.Add(1)
		for p := peak.Load(); current > p && !peak.CompareAndSwap(p, current); p = peak.Load() {
		}
		return &acceptanceTransferConn{Conn: conn, active: &active}, nil
	}
	defer transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			requests.Add(1)
		}
	}})
	path := filepath.Join(t.TempDir(), "verified-public-installer.exe")
	var last updatefeed.DownloadProgress
	events := 0
	lastLog := time.Now()
	started := time.Now()
	_, downloadError := updatefeed.DownloadResumable(ctx, envelope, policy, &http.Client{Transport: transport}, path, updatefeed.TransferOptions{CacheDirectory: cache, Connections: 4, MirrorOrigins: trust.MirrorOrigins}, func(p updatefeed.DownloadProgress) {
		last = p
		events++
		if time.Since(lastLog) > 20*time.Second {
			t.Logf("resumable download %d/%d bytes, retries=%d", p.DownloadedBytes, p.TotalBytes, p.RetryCount)
			lastLog = time.Now()
		}
	})
	report := map[string]any{"publishedVersion": manifest.Version, "compiledClientVersion": appVersion, "actualProductionDownloader": true, "seconds": time.Since(started).Seconds(), "bytes": last.DownloadedBytes, "expectedBytes": manifest.Size, "networkBytes": last.NetworkBytes, "resumedBytes": last.ResumedBytes, "mode": last.Mode, "connections": last.Connections, "retryCount": last.RetryCount, "progressEvents": events, "verifyingReported": last.Verifying, "tcpConnectionsOpened": opened.Load(), "peakOpenTCPConnections": peak.Load(), "HTTPRequests": requests.Load(), "installerExecuted": false, "compiledDowngradePolicyChanged": false, "crossVersionInstalledUpgradeVerified": false}
	if downloadError != nil {
		report["result"] = "FAIL_RESUMABLE_PUBLIC_DOWNLOAD"
		report["error"] = downloadError.Error()
	} else {
		file, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		hash := sha256.New()
		size, e := io.Copy(hash, file)
		file.Close()
		digest := hex.EncodeToString(hash.Sum(nil))
		if e != nil || size != manifest.Size || digest != manifest.SHA256 || !last.Verifying || last.DownloadedBytes != manifest.Size || last.Connections > 4 || peak.Load() > 4 {
			t.Logf("acceptance detail: err=%v size=%d/%d digest=%s/%s verifying=%v downloaded=%d/%d conns=%d peak=%d opened=%d requests=%d mode=%s", e, size, manifest.Size, digest, manifest.SHA256, last.Verifying, last.DownloadedBytes, manifest.Size, last.Connections, peak.Load(), opened.Load(), requests.Load(), last.Mode)
			t.Fatal("public artifact or concurrency verification failed", e, peak.Load())
		}
		report["actualSHA256"] = digest
		report["independentHashMatched"] = true
		report["result"] = "PASS_RESUMABLE_PRODUCTION_DOWNLOADER"
	}
	data, _ := json.MarshalIndent(report, "", "  ")
	file, e := os.OpenFile(reportPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = file.Write(data)
	closeError := file.Close()
	if e != nil || closeError != nil {
		t.Fatal("report write failed")
	}
	if downloadError != nil {
		t.Fatal(downloadError)
	}
	t.Log("report:", reportPath)
}

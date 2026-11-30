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
	"strings"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

type publicSingleStreamTransport struct {
	base              http.RoundTripper
	installerURL      string
	installerRequests int
	bytes             int64
	protocol          string
	readError         string
	lastProgress      time.Time
	log               func(string, ...any)
}

func (p *publicSingleStreamTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" || request.Header.Get("Range") != "" {
		return nil, fmt.Errorf("credentials or ranges refused by acceptance monitor")
	}
	isInstaller := request.URL.String() == p.installerURL
	if isInstaller {
		p.installerRequests++
	}
	response, err := p.base.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if isInstaller {
		p.protocol = response.Proto
		p.lastProgress = time.Now()
		response.Body = &publicSingleStreamBody{ReadCloser: response.Body, monitor: p}
	}
	return response, nil
}

type publicSingleStreamBody struct {
	io.ReadCloser
	monitor *publicSingleStreamTransport
}

func (body *publicSingleStreamBody) Read(buffer []byte) (int, error) {
	n, err := body.ReadCloser.Read(buffer)
	body.monitor.bytes += int64(n)
	if err != nil && err != io.EOF {
		body.monitor.readError = err.Error()
	}
	if time.Since(body.monitor.lastProgress) >= time.Minute {
		body.monitor.log("single response body streamed %d bytes", body.monitor.bytes)
		body.monitor.lastProgress = time.Now()
	}
	return n, err
}

// Legacy single-stream library QA only. DesktopService now uses the resumable
// production downloader, covered by TestPublicResumableDownloadAcceptance.
// The lower policy is local QA so the already published older installer can be
// exercised. It never changes the compiled client's downgrade policy, publishes
// files, supplies user credentials, sends range requests or runs an installer.
func TestPublicUpdateSingleStreamDownloadAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_SINGLE_STREAM") != "1" {
		t.Skip("explicit single-stream public download acceptance required")
	}
	trust := compiledUpdatePolicy()
	if trust == nil {
		t.Fatal("missing compiled trust")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	monitor := &publicSingleStreamTransport{base: transport, log: t.Logf}
	client := &http.Client{Transport: monitor, CheckRedirect: updatefeed.CheckReleaseRedirect}
	feedContext, feedCancel := context.WithTimeout(context.Background(), time.Minute)
	request, err := http.NewRequestWithContext(feedContext, http.MethodGet, trust.FeedURL, nil)
	if err != nil {
		feedCancel()
		t.Fatal(err)
	}
	request.Header.Set("Accept-Encoding", "identity")
	response, err := client.Do(request)
	if err != nil {
		feedCancel()
		t.Fatal("feed request failed", err)
	}
	if response.StatusCode != 200 || response.Uncompressed || response.ContentLength > 65536 {
		response.Body.Close()
		feedCancel()
		t.Fatal("feed HTTP response refused")
	}
	envelope, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	response.Body.Close()
	feedCancel()
	if err != nil || len(envelope) > 65536 {
		t.Fatal("bounded feed read failed")
	}
	policy := trust.Policy
	policy.CurrentVersion = "0.0.0"
	policy.Now = time.Now()
	manifest, err := updatefeed.Verify(envelope, policy)
	if err != nil {
		t.Fatal("signed public feed refused", err)
	}
	monitor.installerURL = manifest.URL
	dir := t.TempDir()
	destination := filepath.Join(dir, "verified-public-installer.exe")
	downloadContext, downloadCancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer downloadCancel()
	started := time.Now()
	progressEvents := 0
	var progressBytes int64
	verificationReported := false
	downloaded, downloadError := updatefeed.DownloadWithProgress(downloadContext, envelope, policy, client, destination, func(progress updatefeed.DownloadProgress) {
		if progress.TotalBytes != manifest.Size || progress.DownloadedBytes < progressBytes {
			t.Fatal("public progress total or ordering mismatch")
		}
		progressEvents++
		progressBytes = progress.DownloadedBytes
		verificationReported = verificationReported || progress.Verifying
	})
	seconds := time.Since(started).Seconds()
	report := map[string]any{"verifiedAt": time.Now().Format(time.RFC3339), "compiledClientVersion": appVersion, "publishedVersion": manifest.Version, "qaPolicyCurrentVersion": "0.0.0", "actualProductionDownloader": false, "legacySingleStreamLibrary": true, "logicalInstallerGETRequests": monitor.installerRequests, "rangeRequests": false, "streamedBytes": monitor.bytes, "expectedBytes": manifest.Size, "expectedSHA256": manifest.SHA256, "protocol": monitor.protocol, "seconds": seconds, "installerExecuted": false, "uploaded": false, "credentialsUsed": false, "realClientDowngradePolicyChanged": false, "crossVersionInstalledUpgradeVerified": false}
	report["progressEvents"] = progressEvents
	report["progressBytes"] = progressBytes
	report["verificationPhaseReported"] = verificationReported
	remaining := 0
	entries, listErr := os.ReadDir(dir)
	if listErr != nil {
		t.Fatal(listErr)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".webdavmount-update-") {
			remaining++
		}
	}
	report["partialTemporaryFilesRemaining"] = remaining
	if downloadError != nil {
		report["result"] = "FAIL_SINGLE_STREAM_PUBLIC_DOWNLOAD"
		report["error"] = downloadError.Error()
		report["bodyReadError"] = monitor.readError
		report["contextError"] = fmt.Sprint(downloadContext.Err())
		_, statErr := os.Stat(destination)
		report["finalDestinationAbsent"] = os.IsNotExist(statErr)
		writePublicSingleStreamReport(t, report)
		t.Fatal("production downloader single-stream acceptance failed", downloadError)
	}
	file, err := os.Open(destination)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	size, hashErr := io.Copy(digest, file)
	closeErr := file.Close()
	actualHash := hex.EncodeToString(digest.Sum(nil))
	if hashErr != nil || closeErr != nil || size != manifest.Size || actualHash != manifest.SHA256 || downloaded != manifest || monitor.installerRequests != 1 || monitor.bytes != manifest.Size || remaining != 0 || progressEvents < 2 || progressBytes != manifest.Size || !verificationReported {
		t.Fatal("independent file/hash/single-response verification failed")
	}
	report["result"] = "PASS_SINGLE_STREAM_PRODUCTION_DOWNLOADER"
	report["actualBytes"] = size
	report["actualSHA256"] = actualHash
	report["downloadedFileRehashedIndependently"] = true
	report["testTempDirectoryRemovedByGoCleanup"] = true
	writePublicSingleStreamReport(t, report)
}
func writePublicSingleStreamReport(t *testing.T, report map[string]any) {
	t.Helper()
	target := os.Getenv("WEBDAVMOUNT_PUBLIC_UPDATE_SINGLE_REPORT")
	if target == "" {
		target = filepath.Join("testdata", fmt.Sprintf("public-single-stream-%d.json", time.Now().UnixNano()))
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
		t.Fatal("acceptance report write failed")
	}
	t.Log("report:", target)
}

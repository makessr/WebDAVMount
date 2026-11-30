package desktop

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

// Bounded, author-only comparison of identical signed-origin ranges. Protocol
// selection is the only client-policy difference; it does not change TLS trust.
func TestPublicUpdateProtocolProbe(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_PUBLIC_PROTOCOL_PROBE") != "1" {
		t.Skip("bounded public protocol probe is opt-in")
	}
	trust := compiledUpdatePolicy()
	request, _ := http.NewRequest(http.MethodGet, trust.FeedURL, nil)
	request.Header.Set("Accept-Encoding", "identity")
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: updatefeed.CheckReleaseRedirect}
	response, e := client.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	if response.StatusCode != 200 || response.Uncompressed {
		response.Body.Close()
		t.Fatal("feed response refused")
	}
	envelope, e := io.ReadAll(io.LimitReader(response.Body, 65537))
	response.Body.Close()
	if e != nil {
		t.Fatal(e)
	}
	policy := trust.Policy
	policy.CurrentVersion = "0.0.0"
	policy.Now = time.Now()
	manifest, e := updatefeed.Verify(envelope, policy)
	if e != nil {
		t.Fatal(e)
	}
	local, e := os.Open(filepath.Join("dist", path.Base(manifest.URL)))
	if e != nil {
		t.Fatal(e)
	}
	defer local.Close()
	digest := sha256.New()
	size, e := io.Copy(digest, io.LimitReader(local, manifest.Size+1))
	if e != nil || size != manifest.Size || hex.EncodeToString(digest.Sum(nil)) != manifest.SHA256 {
		t.Fatal("retained artifact does not match signed public feed")
	}
	first := int64(0)
	length := min(manifest.Size, int64(2<<20))
	expected := make([]byte, length)
	if _, e = local.ReadAt(expected, first); e != nil {
		t.Fatal(e)
	}
	results := []map[string]any{}
	for _, enableH2 := range []bool{false, true} {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetHTTP2(enableH2)
		transport.Protocols = protocols
		if !enableH2 {
			transport.ForceAttemptHTTP2 = false
			transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
			if transport.TLSClientConfig != nil {
				transport.TLSClientConfig = transport.TLSClientConfig.Clone()
				transport.TLSClientConfig.NextProtos = []string{"http/1.1"}
			}
		}
		connection := &http.Client{Transport: transport, CheckRedirect: client.CheckRedirect}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, manifest.URL, nil)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", first, first+length-1))
		req.Header.Set("Accept-Encoding", "identity")
		started := time.Now()
		row := map[string]any{"http2Enabled": enableH2, "rangeBytes": length}
		r, err := connection.Do(req)
		if err != nil {
			row["error"] = err.Error()
		} else {
			row["protocol"] = r.Proto
			row["status"] = r.StatusCode
			if r.StatusCode != 206 || r.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", first, first+length-1, manifest.Size) {
				r.Body.Close()
				cancel()
				transport.CloseIdleConnections()
				t.Fatal("range response refused")
			}
			data, readError := io.ReadAll(io.LimitReader(r.Body, length+1))
			r.Body.Close()
			row["bytes"] = len(data)
			row["contentMatched"] = sha256.Sum256(data) == sha256.Sum256(expected)
			if readError != nil {
				row["error"] = readError.Error()
			}
		}
		row["seconds"] = time.Since(started).Seconds()
		cancel()
		transport.CloseIdleConnections()
		results = append(results, row)
	}
	report := map[string]any{"version": manifest.Version, "sameRange": true, "TLSVerificationUnchanged": true, "results": results, "scope": "one bounded 2MiB range per protocol policy, not an exhaustive cause or benchmark"}
	data, _ := json.MarshalIndent(report, "", "  ")
	out := filepath.Join("testdata", fmt.Sprintf("public-protocol-probe-%d.json", time.Now().UnixNano()))
	if e = os.WriteFile(out, data, 0600); e != nil {
		t.Fatal(e)
	}
	t.Log("report:", out)
}

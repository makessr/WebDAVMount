package desktop

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

type desktopUpdateTransport func(*http.Request) (*http.Response, error)

func (f desktopUpdateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDesktopUpdateChecksMirrorsBeforeGitHub(t *testing.T) {
	s, manifest, sign, _, _ := desktopUpdateFixture(t)
	publicKey := s.updatePolicy.Policy.PublicKey
	s.updatePolicy = compiledUpdatePolicy()
	s.updatePolicy.Policy.PublicKey = publicKey
	manifest.URL = "https://github.com/makessr/WebDAVMount/releases/download/v999.0.0/" + updateProduct + "-999.0.0-setup.exe"
	var hosts []string
	s.updateClient.Transport = desktopUpdateTransport(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		body := sign()
		if req.URL.Host == "gh-proxy.com" {
			body = []byte("invalid feed")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
	})
	state, err := s.CheckForUpdates()
	if err != nil || state.State != "available" || strings.Join(hosts, ",") != "gh-proxy.com,ghproxy.net" {
		t.Fatal(state, err, hosts)
	}
}
func desktopUpdateFixture(t *testing.T) (*DesktopService, *updatefeed.Manifest, func() []byte, []byte, *int) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("synthetic installer never executed")
	hash := sha256.Sum256(body)
	m := &updatefeed.Manifest{Product: updateProduct, Version: "999.0.0", URL: "https://updates.example/setup.exe", Size: int64(len(body)), SHA256: hex.EncodeToString(hash[:]), Expires: "2027-01-01T00:00:00Z"}
	sign := func() []byte {
		payload, _ := json.Marshal(m)
		envelope, _ := json.Marshal(updatefeed.Envelope{Payload: payload, Signature: ed25519.Sign(priv, append([]byte("WebDAVMount/update-feed/v1\x00"), payload...))})
		return envelope
	}
	count := new(int)
	s := &DesktopService{updatePolicy: &DesktopUpdatePolicy{FeedURL: "https://updates.example/feed.json", Policy: updatefeed.Policy{Product: updateProduct, PublicKey: pub, AllowedHosts: []string{"updates.example"}, MaxBytes: 1 << 20}}, updateNow: func() time.Time { return time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC) }}
	s.updateClient = &http.Client{Transport: desktopUpdateTransport(func(r *http.Request) (*http.Response, error) {
		*count++
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("credentials sent")
		}
		data := sign()
		if r.URL.Path == "/setup.exe" {
			data = body
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Header: http.Header{}, Request: r}, nil
	})}
	return s, m, sign, body, count
}
func TestDesktopUpdateDefaultMakesNoRequests(t *testing.T) {
	s := &DesktopService{updateClient: &http.Client{Transport: desktopUpdateTransport(func(*http.Request) (*http.Response, error) {
		t.Error("default update made request")
		return nil, errors.New("unexpected")
	})}}
	for _, action := range []func() (UpdateState, error){s.CheckForUpdates, s.DownloadUpdate} {
		state, err := action()
		if err != nil || state.Configured || state.State != "unconfigured" || state.CurrentVersion != appVersion {
			t.Fatal(state, err)
		}
	}
}
func TestDesktopUpdateChecksDownloadsWithoutExecution(t *testing.T) {
	s, _, _, body, count := desktopUpdateFixture(t)
	state, err := s.CheckForUpdates()
	if err != nil || state.State != "available" || state.AvailableVersion != "999.0.0" {
		t.Fatal(state, err)
	}
	path := filepath.Join(t.TempDir(), "setup.exe")
	s.chooseUpdateFile = func() (string, error) { return path, nil }
	state, err = s.DownloadUpdate()
	if err != nil || state.State != "downloaded" || state.DownloadedPath != path || *count != 2 {
		t.Fatal(state, err, *count)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatal(err)
	}
	state, err = s.DownloadUpdate()
	if err == nil || state.State != "error" || *count != 2 {
		t.Fatal("existing file not refused before network", state, err)
	}
	got, _ = os.ReadFile(path)
	if !bytes.Equal(got, body) {
		t.Fatal("existing update modified")
	}
}
func TestDesktopUpdateCancellationExpiryAndBusy(t *testing.T) {
	s, _, _, _, count := desktopUpdateFixture(t)
	if _, err := s.CheckForUpdates(); err != nil {
		t.Fatal(err)
	}
	s.chooseUpdateFile = func() (string, error) { return "", nil }
	state, err := s.DownloadUpdate()
	if err != nil || !state.Cancelled || state.State != "available" || *count != 1 {
		t.Fatal(state, err)
	}
	_, finish, err := s.beginOperation("other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CheckForUpdates(); err == nil {
		t.Fatal("overlap accepted")
	}
	finish()
	s.updateNow = func() time.Time { return time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC) }
	state, err = s.DownloadUpdate()
	if err == nil || state.State != "error" || *count != 1 {
		t.Fatal("expired download requested", state, err)
	}
}
func TestDesktopUpdateSameVersionRequiresValidTrust(t *testing.T) {
	s, m, _, _, _ := desktopUpdateFixture(t)
	m.Version = appVersion
	state, err := s.CheckForUpdates()
	if err != nil || state.State != "current" {
		t.Fatal(state, err)
	}
	m.Expires = "2020-01-01T00:00:00Z"
	state, err = s.CheckForUpdates()
	if err == nil || state.State != "error" {
		t.Fatal("expired same-version hidden", state, err)
	}
	s, m, _, _, _ = desktopUpdateFixture(t)
	m.Version = appVersion
	m.Product = "other"
	if _, err = s.CheckForUpdates(); err == nil {
		t.Fatal("wrong product hidden")
	}
}

func TestDesktopUpdateOlderVerifiedReleaseIsNotAnError(t *testing.T) {
	s, m, _, _, count := desktopUpdateFixture(t)
	m.Version = "0.1.0"
	state, err := s.CheckForUpdates()
	if err != nil || state.State != "current" || state.AvailableVersion != "" || state.Message != "当前版本高于线上发布版本，暂无可用更新" {
		t.Fatal(state, err)
	}
	s.chooseUpdateFile = func() (string, error) { t.Fatal("older release opened download picker"); return "", nil }
	if _, err = s.DownloadUpdate(); err == nil || *count != 1 {
		t.Fatal("older release download was allowed", err, *count)
	}
	for _, failure := range []string{"expired", "wrong-product"} {
		s, m, _, _, _ = desktopUpdateFixture(t)
		m.Version = "0.1.0"
		if failure == "expired" {
			m.Expires = "2020-01-01T00:00:00Z"
		} else {
			m.Product = "other"
		}
		if state, err = s.CheckForUpdates(); err == nil || state.State != "error" {
			t.Fatal("untrusted older release hidden", failure, state, err)
		}
	}
}
func TestDesktopUpdateFeedRejectionsAndCancel(t *testing.T) {
	for _, scenario := range []string{"redirect", "oversized", "signature", "transport", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, _, _, _ := desktopUpdateFixture(t)
			entered := make(chan struct{})
			s.updateClient = &http.Client{Transport: desktopUpdateTransport(func(r *http.Request) (*http.Response, error) {
				switch scenario {
				case "transport":
					return nil, errors.New("synthetic-private-service-error")
				case "cancel":
					close(entered)
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				status := 200
				body := []byte("invalid signed manifest")
				headers := http.Header{}
				if scenario == "redirect" {
					status = 302
					headers.Set("Location", "https://other.example/feed")
				}
				if scenario == "oversized" {
					body = []byte(strings.Repeat("x", 65537))
				}
				return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
			})}
			type result struct {
				state UpdateState
				err   error
			}
			done := make(chan result, 1)
			go func() { state, err := s.CheckForUpdates(); done <- result{state, err} }()
			if scenario == "cancel" {
				select {
				case <-entered:
					s.CancelOperation()
				case <-time.After(time.Second):
					t.Fatal("request not entered")
				}
			}
			select {
			case got := <-done:
				if got.err == nil || strings.Contains(got.err.Error(), "synthetic-private") {
					t.Fatal(got)
				}
				if scenario == "cancel" && (!got.state.Cancelled || got.state.State != "idle") {
					t.Fatal(got)
				}
			case <-time.After(time.Second):
				t.Fatal("request did not finish")
			}
			_, finish, err := s.beginOperation("next")
			if err != nil {
				t.Fatal(err)
			}
			finish()
		})
	}
}

func TestDesktopUpdateTrustConfigurationBlocksRequest(t *testing.T) {
	for _, scenario := range []string{"http", "empty-key", "empty-hosts"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, _, _, count := desktopUpdateFixture(t)
			switch scenario {
			case "http":
				s.updatePolicy.FeedURL = "http://updates.example/feed"
			case "empty-key":
				s.updatePolicy.Policy.PublicKey = nil
			case "empty-hosts":
				s.updatePolicy.Policy.AllowedHosts = nil
			}
			if _, err := s.CheckForUpdates(); err == nil || *count != 0 {
				t.Fatal("invalid configuration made request", err, *count)
			}
		})
	}
}
func TestDesktopUpdateDownloadCancelPreservesAvailable(t *testing.T) {
	s, _, _, _, _ := desktopUpdateFixture(t)
	if _, err := s.CheckForUpdates(); err != nil {
		t.Fatal(err)
	}
	s.chooseUpdateFile = func() (string, error) { return filepath.Join(t.TempDir(), "cancelled.exe"), nil }
	entered := make(chan struct{})
	s.updateClient = &http.Client{Transport: desktopUpdateTransport(func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	type result struct {
		state UpdateState
		err   error
	}
	done := make(chan result, 1)
	go func() { state, err := s.DownloadUpdate(); done <- result{state, err} }()
	select {
	case <-entered:
		s.CancelOperation()
	case <-time.After(time.Second):
		t.Fatal("download not entered")
	}
	select {
	case got := <-done:
		if got.err == nil || got.err.Error() != "操作已取消" || !got.state.Cancelled || got.state.State != "available" || got.state.AvailableVersion != "999.0.0" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel failed")
	}
}
func TestDesktopUpdateDialogCannotBypassExpiry(t *testing.T) {
	s, _, _, _, count := desktopUpdateFixture(t)
	if _, err := s.CheckForUpdates(); err != nil {
		t.Fatal(err)
	}
	s.chooseUpdateFile = func() (string, error) {
		s.updateNow = func() time.Time { return time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC) }
		return filepath.Join(t.TempDir(), "expired.exe"), nil
	}
	state, err := s.DownloadUpdate()
	if err == nil || state.State != "error" || *count != 1 {
		t.Fatal("expired picker download made request", state, err)
	}
}

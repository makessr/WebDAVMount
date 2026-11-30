package desktop

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
	"webdavmount/internal/updatefeed"

	"golang.org/x/sys/windows"
)

// Run in a separate test process with an isolated, silent NSIS test installer.
func TestSignedUpdateHandsOffToNSIS(t *testing.T) {
	root := os.Getenv("WEBDAVMOUNT_SIGNED_UPDATE_FIXTURE")
	if root == "" {
		t.Skip("requires an isolated NSIS installer fixture")
	}
	data, err := os.ReadFile(filepath.Join(root, "isolated-setup.exe"))
	if err != nil {
		t.Fatal(err)
	}
	key, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	const host = "example.com" // The TLS fixture's certificate, reached only over loopback.
	manifest := updatefeed.Manifest{Product: "WebDAVMount", Version: "0.42.1", URL: "https://" + host + "/setup.exe",
		Size: int64(len(data)), SHA256: hex.EncodeToString(hash[:]), Expires: time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}
	payload, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	feed, err := json.Marshal(updatefeed.Envelope{Payload: payload,
		Signature: ed25519.Sign(signer, append([]byte("WebDAVMount/update-feed/v1\x00"), payload...))})
	if err != nil {
		t.Fatal(err)
	}
	var ranges, activeRanges, concurrentRanges atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/feed.json":
			_, _ = w.Write(feed)
		case "/setup.exe":
			if r.Header.Get("Range") != "" {
				ranges.Add(1)
				active := activeRanges.Add(1)
				defer activeRanges.Add(-1)
				for peak := concurrentRanges.Load(); active > peak; peak = concurrentRanges.Load() {
					if concurrentRanges.CompareAndSwap(peak, active) {
						break
					}
				}
				// Keep local requests open long enough to measure concurrent streams.
				time.Sleep(100 * time.Millisecond)
			}
			http.ServeContent(w, r, "setup.exe", time.Time{}, bytes.NewReader(data))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := server.Client()
	transport := client.Transport.(*http.Transport)
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != host+":443" {
			return nil, errors.New("unexpected test destination")
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		t.Fatal(err)
	}
	if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		windows.CloseHandle(job)
		t.Fatal(err)
	}
	// Hold the kill-on-close job until the owning test process exits.
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newDesktop(filepath.Join(root, "profile-data"), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.shutdown()
	s.updatePolicy = &DesktopUpdatePolicy{FeedURL: "https://" + host + "/feed.json",
		Policy: updatefeed.Policy{Product: "WebDAVMount", PublicKey: key, AllowedHosts: []string{host}, MaxBytes: 256 << 20}}
	s.updateClient = client
	// The fixture installs 0.42.0 and replaces it with the 0.42.1 payload.
	// Use the previous version in this isolated fixture build.
	if appVersion != "0.42.0" {
		t.Fatal("fixture must compile with the previous app version")
	}
	download := filepath.Join(root, "downloaded-setup.exe")
	s.chooseUpdateFile = func() (string, error) { return download, nil }
	s.startUpdateInstaller = startUpdateInstaller
	exit := make(chan struct{}, 1)
	s.exit = func() { exit <- struct{}{} }
	if state, err := s.CheckForUpdates(); err != nil || state.State != "available" || state.AvailableVersion != manifest.Version {
		t.Fatalf("signed feed discovery: %+v, %v", state, err)
	}
	if state, err := s.DownloadUpdate(); err != nil || state.State != "installing" || concurrentRanges.Load() != 4 {
		t.Fatalf("segmented download or NSIS launch: %+v, peak requests=%d, %v", state, concurrentRanges.Load(), err)
	}
	select {
	case <-exit:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not request exit")
	}
	if _, _, err = s.beginOperation("after-handoff"); err == nil {
		t.Fatal("client accepted work after installer handoff")
	}
	t.Logf("verified %d bytes via %d range requests (%d concurrent); detached NSIS, requested exit and rejected new work", len(data), ranges.Load(), concurrentRanges.Load())
}

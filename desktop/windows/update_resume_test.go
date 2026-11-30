package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

func TestDesktopUpdateResumeAcrossServiceRestartAndClear(t *testing.T) {
	for _, clearProgress := range []bool{false, true} {
		t.Run(fmt.Sprint(clearProgress), func(t *testing.T) {
			s, m, sign, _, _ := desktopUpdateFixture(t)
			s.dir = t.TempDir()
			s.updatePolicy.Policy.MaxBytes = 32 << 20
			body := bytes.Repeat([]byte("synthetic-update"), int(updatefeed.TransferChunkSize*3/16)+1)
			body = body[:updatefeed.TransferChunkSize*3-31]
			hash := sha256.Sum256(body)
			m.Size = int64(len(body))
			m.SHA256 = hex.EncodeToString(hash[:])
			var fail atomic.Bool
			fail.Store(true)
			var firstPartRequests atomic.Int32
			client := &http.Client{Transport: desktopUpdateTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/feed.json" {
					data := sign()
					return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}, Request: r}, nil
				}
				first, last := int64(-1), int64(-1)
				fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last)
				if first < 0 || last < first || last >= int64(len(body)) {
					return nil, fmt.Errorf("fixture range invalid")
				}
				if last > 0 && first == 0 {
					firstPartRequests.Add(1)
				}
				if fail.Load() && first >= updatefeed.TransferChunkSize {
					deadline := time.Now().Add(2 * time.Second)
					for {
						if _, e := os.Stat(filepath.Join(s.updateDownloadCache(), "part-00000.json")); e == nil {
							break
						}
						if time.Now().After(deadline) {
							return nil, fmt.Errorf("first receipt missing")
						}
						select {
						case <-r.Context().Done():
							return nil, r.Context().Err()
						case <-time.After(time.Millisecond):
						}
					}
					return &http.Response{StatusCode: 403, ContentLength: 0, Body: io.NopCloser(bytes.NewReader(nil)), Header: http.Header{}, Request: r}, nil
				}
				headers := http.Header{"Etag": []string{`"resume-fixture"`}}
				headers.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, len(body)))
				return &http.Response{StatusCode: 206, ContentLength: last - first + 1, Body: io.NopCloser(bytes.NewReader(body[first : last+1])), Header: headers, Request: r}, nil
			})}
			s.updateClient = client
			if _, e := s.CheckForUpdates(); e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(t.TempDir(), "first.exe")
			s.chooseUpdateFile = func() (string, error) { return path, nil }
			state, e := s.DownloadUpdate()
			if e == nil || state.State != "error" || !state.ResumeAvailable || state.ResumedBytes != updatefeed.TransferChunkSize || state.AvailableVersion != m.Version {
				t.Fatal("resume state missing after interruption", state, e)
			}
			if _, e = os.Stat(path); !os.IsNotExist(e) {
				t.Fatal("partial installation file published")
			}
			restarted := &DesktopService{dir: s.dir, updatePolicy: s.updatePolicy, updateClient: client, updateNow: s.updateNow}
			state, e = restarted.CheckForUpdates()
			if e != nil || !state.ResumeAvailable || state.ResumedBytes != updatefeed.TransferChunkSize || state.NetworkBytes != 0 {
				t.Fatal("restart lost resume hint", state, e)
			}
			if clearProgress {
				keep := filepath.Join(s.updateDownloadCache(), "keep.txt")
				os.WriteFile(keep, []byte("keep"), 0600)
				state, e = restarted.ClearUpdateDownloadCache()
				if e != nil || state.ResumeAvailable || updatefeed.CachedTransferBytes(s.updateDownloadCache(), *m) != 0 {
					t.Fatal(state, e)
				}
				if _, e = os.Stat(keep); e != nil {
					t.Fatal("clearing cache removed unrelated file")
				}
				return
			}
			fail.Store(false)
			path = filepath.Join(t.TempDir(), "continued.exe")
			restarted.chooseUpdateFile = func() (string, error) { return path, nil }
			state, e = restarted.DownloadUpdate()
			if e != nil || state.State != "downloaded" {
				t.Fatal(state, e)
			}
			data, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(data, body) || firstPartRequests.Load() != 1 {
				t.Fatal("did not resume exact existing segment", e, firstPartRequests.Load())
			}
		})
	}
}

func TestDesktopClearUpdateCacheRefusesDuringOtherOperation(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	_, finish, e := s.beginOperation("fixture")
	if e != nil {
		t.Fatal(e)
	}
	defer finish()
	if _, e = s.ClearUpdateDownloadCache(); e == nil {
		t.Fatal("cache cleared during active operation")
	}
}

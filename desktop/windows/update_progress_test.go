package desktop

import (
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestDesktopUpdateLiveProgressAndCancel(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "cancel"}[cancel], func(t *testing.T) {
			s, _, _, body, _ := desktopUpdateFixture(t)
			if _, err := s.CheckForUpdates(); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "update.exe")
			s.chooseUpdateFile = func() (string, error) { return target, nil }
			release := make(chan struct{})
			s.updateClient = &http.Client{Transport: desktopUpdateTransport(func(req *http.Request) (*http.Response, error) {
				reader, writer := io.Pipe()
				go func() {
					select {
					case <-time.After(550 * time.Millisecond):
					case <-req.Context().Done():
						writer.CloseWithError(req.Context().Err())
						return
					}
					if _, err := writer.Write(body[:len(body)/2]); err != nil {
						return
					}
					select {
					case <-release:
						writer.Write(body[len(body)/2:])
						writer.Close()
					case <-req.Context().Done():
						writer.CloseWithError(req.Context().Err())
					}
				}()
				return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Body: reader, Header: http.Header{}, Request: req}, nil
			})}
			done := make(chan error, 1)
			go func() { _, err := s.DownloadUpdate(); done <- err }()
			deadline := time.Now().Add(3 * time.Second)
			for {
				state := s.UpdateInfo()
				if state.DownloadedBytes > 0 {
					if state.State != "downloading" || state.TotalBytes != int64(len(body)) || state.DownloadedBytes >= state.TotalBytes || state.BytesPerSecond <= 0 || state.ElapsedSeconds <= 0 || state.RemainingSeconds == nil {
						t.Fatal("missing live progress", state)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("no progress while native operation is busy")
				}
				time.Sleep(5 * time.Millisecond)
			}
			if cancel {
				s.CancelOperation()
			} else {
				close(release)
			}
			select {
			case err := <-done:
				state := s.UpdateInfo()
				if cancel {
					if err == nil || !state.Cancelled || state.State != "available" || state.RetryCount != 0 {
						t.Fatal("cancel state", state, err)
					}
				} else if err != nil || state.State != "downloaded" {
					t.Fatal("completion state", state, err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("download did not finish")
			}
		})
	}
}

func TestDesktopUpdateProgressStallDoesNotInventETA(t *testing.T) {
	s, _, _, _, _ := desktopUpdateFixture(t)
	s.setUpdateState(UpdateState{State: "downloading", DownloadedBytes: 10, TotalBytes: 100, BytesPerSecond: 50, startedAt: time.Now().Add(-10 * time.Second), lastByteAt: time.Now().Add(-4 * time.Second)})
	state := s.UpdateInfo()
	if state.BytesPerSecond != 0 || state.RemainingSeconds != nil || state.ElapsedSeconds < 10 {
		t.Fatal(state)
	}
}

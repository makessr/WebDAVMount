package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
)

func TestCapturedOlderPublicFeedAcceptance(t *testing.T) {
	path := os.Getenv("WEBDAVMOUNT_OLDER_FEED_FIXTURE")
	if path == "" {
		t.Skip("explicit captured public feed required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	trust := compiledUpdatePolicy()
	trust.MirrorOrigins = nil
	s := &DesktopService{updatePolicy: trust, updateClient: &http.Client{Transport: desktopUpdateTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.String() != trust.FeedURL {
			t.Fatal("unexpected installer request")
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}, Request: req}, nil
	})}}
	state, err := s.CheckForUpdates()
	if err != nil || state.State != "current" || state.Message != "当前版本高于线上发布版本，暂无可用更新" || requests != 1 {
		t.Fatal(state, err, requests)
	}
	if path := os.Getenv("WEBDAVMOUNT_OLDER_FEED_REPORT"); path != "" {
		data, _ := json.MarshalIndent(map[string]any{"status": "PASS", "compiledVersion": appVersion, "state": state.State, "message": state.Message, "input": "captured actual signed public feed", "transport": "controlled local; compiled trust unchanged", "installerRequested": false}, "", "  ")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
}

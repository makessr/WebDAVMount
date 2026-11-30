package desktop

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A successful header does not mean the response body has finished arriving.
func TestCancelDirectoryWhileResponseBodyIsStreaming(t *testing.T) {
	for _, prefix := range []string{`{"list":[`, `{"list":[]}`} {
		t.Run(prefix, func(t *testing.T) {
			entered := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				io.WriteString(w, prefix)
				w.(http.Flusher).Flush()
				close(entered)
				<-r.Context().Done()
			}))
			defer server.Close()
			s := &DesktopService{addr: server.URL, client: server.Client(), profiles: []Profile{{ID: "fixture"}}}
			result := make(chan error, 1)
			go func() { _, err := s.Browse("fixture", ""); result <- err }()
			<-entered
			s.CancelOperation()
			select {
			case err := <-result:
				if err == nil || err.Error() != "操作已取消" {
					t.Fatalf("cancelled body classified as %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("stream cancellation blocked")
			}
		})
	}
}

func TestDirectoryResponseBodyTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"list":[`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 150 * time.Millisecond
	s := &DesktopService{addr: server.URL, client: client, profiles: []Profile{{ID: "fixture"}}}
	if _, err := s.Browse("fixture", ""); err == nil || err.Error() != "操作超时，请检查网络或网盘服务后重试" {
		t.Fatalf("body timeout classified as %v", err)
	}
}

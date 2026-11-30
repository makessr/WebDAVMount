package desktop

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestCancelledBrowsePreservesHealthAndCanRetry(t *testing.T) {
	for _, previous := range []string{"", "最近目录读取成功", "最近读取失败：账号或应用密码无效"} {
		t.Run(previous, func(t *testing.T) {
			var calls atomic.Int32
			entered := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				if calls.Add(1) == 1 {
					io.WriteString(w, `{"list":[`)
					w.(http.Flusher).Flush()
					close(entered)
					<-r.Context().Done()
					return
				}
				io.WriteString(w, `{"list":[{"Name":"重试成功.txt"}]}`)
			}))
			defer server.Close()
			s := &DesktopService{addr: server.URL, client: server.Client(), profiles: []Profile{{ID: "fixture"}}, health: map[string]string{}, desired: map[string]bool{"fixture": true}, maintenance: loadMaintenance(t.TempDir())}
			if previous != "" {
				s.health["fixture"] = previous
			}
			s.maintenance.settings.RemoteChecks = true
			s.maintenanceAccess("fixture", nil)
			probe := s.MaintenanceInfo().Connections["fixture"]
			result := make(chan error, 1)
			go func() { _, err := s.Browse("fixture", ""); result <- err }()
			<-entered
			s.CancelOperation()
			select {
			case err := <-result:
				if err == nil || err.Error() != "操作已取消" {
					t.Fatal("not cancelled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("cancel blocked")
			}
			if got := s.health["fixture"]; got != previous {
				t.Fatalf("cancel changed remote health: %q -> %q", previous, got)
			}
			if previous == "" && len(s.health) != 0 {
				t.Fatal("cancel invented an unknown health entry")
			}
			if !reflect.DeepEqual(probe, s.MaintenanceInfo().Connections["fixture"]) {
				t.Fatal("cancel changed background probe")
			}
			if !s.desired["fixture"] {
				t.Fatal("cancel removed mount intention")
			}
			listing, err := s.Browse("fixture", "")
			if err != nil || len(listing["list"].([]any)) != 1 {
				t.Fatal("retry failed", listing, err)
			}
			if s.health["fixture"] != "最近目录读取成功" {
				t.Fatal("retry did not refresh health")
			}
		})
	}
}

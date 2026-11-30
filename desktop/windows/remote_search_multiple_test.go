package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMultipleRemoteSearchBudgetsAndCancellation(t *testing.T) {
	t.Run("budget and scope", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				FS, Remote string
				Opt        map[string]bool
			}
			if r.URL.Path != "/operations/list" || json.NewDecoder(r.Body).Decode(&request) != nil || request.Remote != "" || request.Opt["recurse"] {
				t.Error("unexpected engine request", r.URL.Path, request.Remote)
				http.Error(w, "bad request", 400)
				return
			}
			switch request.FS {
			case "one:":
				entries := make([]map[string]any, 501)
				entries[0] = searchTestEntry("hit.txt", false)
				for i := 1; i < len(entries); i++ {
					entries[i] = searchTestEntry(fmt.Sprintf("hit-%d.txt", i), false)
				}
				searchReply(w, entries...)
			case "two:":
				searchReply(w, searchTestEntry("hit.txt", false))
			default:
				t.Error("unselected connection requested", request.FS)
			}
		}))
		defer server.Close()
		s := &DesktopService{addr: server.URL, client: server.Client(), profiles: []Profile{{ID: "one", Name: "工作"}, {ID: "two", Name: "个人"}, {ID: "outside"}}}
		result, err := s.SearchMultipleRemotes(MultiRemoteSearchRequest{ProfileIDs: []string{"two", "one"}, Query: "hit", Kind: "files"})
		if err != nil || result.Phase != "partial" || len(result.Drives) != 2 || len(result.Items) != 501 {
			t.Fatal("unexpected search count, scope or phase", len(result.Items), result.Drives, err)
		}
		if result.Drives[0].Phase != "limited" || result.Drives[1].Phase != "done" ||
			result.Items[0].Path != "hit.txt" || result.Items[0].ProfileID != "one" ||
			result.Items[500].Path != "hit.txt" || result.Items[500].ProfileName != "个人" {
			t.Fatal("shared path or per-drive budget was lost", result.Drives)
		}
		if state := s.RemoteSearchResults(); state.Phase != "" {
			t.Fatal("multi-drive search polluted single-drive results")
		}
		if _, err := s.SearchMultipleRemotes(MultiRemoteSearchRequest{ProfileIDs: []string{"one", "one"}, Query: "hit", Kind: "all"}); err == nil {
			t.Fatal("duplicate selection accepted")
		}
	})

	t.Run("cancel and keep matches", func(t *testing.T) {
		waiting := make(chan struct{})
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			if dir != "" {
				t.Error("unexpected request after cancellation", dir)
			}
			searchReply(w, searchTestEntry("hit.txt", false), searchTestEntry("child", true))
		})
		s.profiles = append(s.profiles, Profile{ID: "not-started", Name: "后续"})
		s.waitRemoteSearch = func(ctx context.Context) error {
			close(waiting)
			<-ctx.Done()
			return ctx.Err()
		}
		go func() {
			select {
			case <-waiting:
				s.CancelOperation()
			case <-time.After(3 * time.Second):
				t.Error("directory scan did not reach cancellation point")
			}
		}()
		result, err := s.SearchMultipleRemotes(MultiRemoteSearchRequest{ProfileIDs: []string{"search-profile", "not-started"}, Query: "hit", Kind: "all", Recursive: true})
		if err != nil || result.Phase != "cancelled" || len(result.Items) != 1 || len(result.Drives) != 2 ||
			result.Drives[0].Phase != "cancelled" || result.Drives[1].Phase != "not_started" {
			t.Fatal(result, err)
		}
	})
}

func TestMultipleRemoteSearchRealWebDAVFailureIsolation(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_MANAGER_ACCEPTANCE") != "1" {
		t.Skip("explicit isolated remote acceptance")
	}
	s := migrationTestDesktop(t)
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 3 {
		t.Fatal("three unused letters required", err)
	}
	root := t.TempDir()
	for _, name := range []string{"office", "home"} {
		path := filepath.Join(root, name, "子目录")
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "月度报告.txt"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := startConnectionAcceptanceDAV(t, s.cmd.Path, root)
	reject := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer reject.Close()
	save := func(name, drive, url string) Profile {
		t.Helper()
		profile, err := s.Save(Profile{Name: name, Drive: drive, URL: url})
		if err != nil {
			t.Fatal(err)
		}
		return profile
	}
	office := save("工作", drives[0], endpoint+"/office/")
	broken := save("故障", drives[1], reject.URL)
	home := save("个人", drives[2], endpoint+"/home/")
	report, err := s.SearchMultipleRemotes(MultiRemoteSearchRequest{
		ProfileIDs: []string{office.ID, broken.ID, home.ID}, Query: "报告", Kind: "files", Recursive: true,
	})
	if err != nil || report.Phase != "partial" || len(report.Items) != 2 || len(report.Drives) != 3 {
		t.Fatal(report, err)
	}
	if report.Drives[1].Phase != "failed" || report.Items[0].ProfileID != office.ID ||
		report.Items[1].ProfileID != home.ID || report.Items[0].Path != "子目录/月度报告.txt" || report.Items[0].Path != report.Items[1].Path {
		t.Fatal(report)
	}
	if len(s.desired) != 0 {
		t.Fatal("search mounted a drive")
	}
}

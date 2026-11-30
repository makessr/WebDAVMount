package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func searchTestEntry(p string, dir bool) map[string]any {
	return map[string]any{"Path": p, "Name": "untrusted-name", "IsDir": dir, "Size": float64(5), "ModTime": "2026-11-17T00:00:00Z"}
}
func searchTestService(t *testing.T, handler func(http.ResponseWriter, *http.Request, string)) *DesktopService {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/operations/list" || r.Method != "POST" {
			t.Error("unexpected engine action", r.Method, r.URL.Path)
			http.Error(w, "bad method", 400)
			return
		}
		var input struct {
			FS     string `json:"fs"`
			Remote string `json:"remote"`
			Opt    struct {
				Recurse bool `json:"recurse"`
			} `json:"opt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if input.FS != "search-profile:" || input.Opt.Recurse {
			t.Error("wrong scope or unbounded recursive request")
		}
		handler(w, r, input.Remote)
	}))
	t.Cleanup(server.Close)
	return &DesktopService{addr: server.URL, client: server.Client(), profiles: []Profile{{ID: "search-profile", Password: "never-return-password"}}, waitRemoteSearch: func(context.Context) error { return nil }}
}
func searchReply(w http.ResponseWriter, entries ...map[string]any) {
	json.NewEncoder(w).Encode(map[string]any{"list": entries})
}

func TestRemoteSearchScopeKindsAndNoContentDownloads(t *testing.T) {
	for _, kind := range []string{"all", "files", "folders"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
				calls.Add(1)
				switch dir {
				case "":
					searchReply(w, searchTestEntry("报告目录", true), searchTestEntry("报告.TXT", false), searchTestEntry("other", true))
				case "报告目录":
					searchReply(w, searchTestEntry("报告目录/子报告.txt", false))
				case "other":
					searchReply(w, searchTestEntry("other/报告.PDF", false))
				default:
					t.Error("unexpected traversal", dir)
				}
			})
			result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: " 报告 ", Kind: kind, Recursive: true})
			want := map[string]int{"all": 4, "files": 3, "folders": 1}[kind]
			if err != nil || result.Phase != "done" || result.Matched != want || result.Directories != 3 || calls.Load() != 3 || result.Active {
				t.Fatal(result, err)
			}
			for _, entry := range result.Items {
				if entry.Name == "untrusted-name" {
					t.Fatal("trusted arbitrary display name")
				}
			}
			progress := s.RemoteSearchProgress()
			if len(progress.Items) != 0 {
				t.Fatal("polling unnecessarily returned result list")
			}
			encoded, _ := json.Marshal(result)
			if strings.Contains(string(encoded), "never-return-password") {
				t.Fatal("credential returned")
			}
			result.Items[0].Name = "changed-client-copy"
			if s.RemoteSearchResults().Items[0].Name == "changed-client-copy" {
				t.Fatal("results alias internal state")
			}
			if err = s.ClearRemoteSearch(); err != nil || s.RemoteSearchProgress().Phase != "" {
				t.Fatal("results not discarded")
			}
		})
	}
	var called []string
	s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
		called = append(called, dir)
		searchReply(w, searchTestEntry("base/Report.TXT", false), searchTestEntry("base/sub", true))
	})
	result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Base: "base", Query: "report", Kind: "files", Recursive: false})
	if err != nil || result.Matched != 1 || len(called) != 1 || called[0] != "base" {
		t.Fatal(result, err, called)
	}
}

func TestRemoteSearchRejectsInvalidPathsAndWrongEngineEntries(t *testing.T) {
	unknown := searchTestEntry("unknown.bin", false)
	unknown["Size"] = float64(-1)
	if item, ok := parseSearchItem(unknown, ""); !ok || item.Size != -1 {
		t.Fatal("unknown size was represented as zero", item)
	}
	for _, base := range []string{"../escape", "/root", `base\child`, "base/../escape", "base//child", "base/", "\x00"} {
		s := &DesktopService{}
		if _, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "id", Base: base, Query: "x", Kind: "all"}); err == nil {
			t.Fatal("invalid base accepted", base)
		}
	}
	s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
		searchReply(w, searchTestEntry("../outside", true), searchTestEntry("wrong/child", true), searchTestEntry("valid", false), searchTestEntry("valid", false))
	})
	result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "valid", Kind: "all", Recursive: true})
	if err != nil || result.Phase != "partial" || result.Skipped != 3 || result.Matched != 1 || result.Directories != 1 {
		t.Fatal(result, err)
	}
	for _, query := range []string{"", strings.Repeat("a", 129), "line\nword"} {
		if _, err = s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: query, Kind: "all"}); err == nil {
			t.Fatal("invalid keyword accepted")
		}
	}
}

func TestRemoteSearchCancellationKeepsPartialResultsAndReleasesOperation(t *testing.T) {
	entered := make(chan struct{})
	var calls atomic.Int32
	s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
		calls.Add(1)
		if dir == "" {
			searchReply(w, searchTestEntry("hit.txt", false), searchTestEntry("sub", true))
			return
		}
		close(entered)
		<-r.Context().Done()
	})
	done := make(chan RemoteSearchState, 1)
	go func() {
		state, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "hit", Kind: "all", Recursive: true})
		if err != nil {
			t.Error(err)
		}
		done <- state
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("subdirectory not requested")
	}
	if s.ClearRemoteSearch() == nil {
		t.Fatal("active results were cleared")
	}
	if _, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "new", Kind: "all"}); err == nil {
		t.Fatal("parallel search accepted")
	}
	s.CancelOperation()
	select {
	case result := <-done:
		if result.Phase != "cancelled" || result.Matched != 1 || calls.Load() != 2 {
			t.Fatal(result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation did not finish")
	}
	_, finish, err := s.beginOperation("next")
	if err != nil {
		t.Fatal(err)
	}
	finish()
}

func TestRemoteSearchBoundsPartialAndProviderStop(t *testing.T) {
	t.Run("depth", func(t *testing.T) {
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			next := "d"
			if dir != "" {
				next = dir + "/d"
			}
			searchReply(w, searchTestEntry(next, true))
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "missing", Kind: "all", Recursive: true})
		if err != nil || result.Limit != "depth" || result.Directories != searchDepthLimit+1 {
			t.Fatal(result, err)
		}
	})
	t.Run("root-failure-private", func(t *testing.T) {
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]any{"error": "private provider message"})
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "SECRET_SEARCH_WORD", Kind: "all", Recursive: true})
		if err == nil || result.Phase != "failed" || result.Active || strings.Contains(err.Error(), "private") {
			t.Fatal(result, err)
		}
		data, _ := json.Marshal(s.Diagnostics())
		if strings.Contains(string(data), "SECRET_SEARCH_WORD") || strings.Contains(string(data), "private") {
			t.Fatal("search input or upstream detail leaked into diagnostics")
		}
	})
	t.Run("results", func(t *testing.T) {
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			entries := make([]map[string]any, 1200)
			for i := range entries {
				entries[i] = searchTestEntry(fmt.Sprintf("hit-%04d", i), false)
			}
			searchReply(w, entries...)
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "hit", Kind: "all"})
		if err != nil || result.Limit != "results" || len(result.Items) != 1000 || result.Scanned != 1000 {
			t.Fatal(result, err)
		}
	})
	t.Run("entries", func(t *testing.T) {
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			entries := make([]map[string]any, 50001)
			for i := range entries {
				entries[i] = searchTestEntry(fmt.Sprintf("item-%05d", i), false)
			}
			searchReply(w, entries...)
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "never-match", Kind: "all"})
		if err != nil || result.Limit != "entries" || result.Scanned != 50000 {
			t.Fatal(result, err)
		}
	})
	t.Run("directories", func(t *testing.T) {
		var calls atomic.Int32
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			calls.Add(1)
			if dir != "" {
				searchReply(w)
				return
			}
			entries := make([]map[string]any, 510)
			for i := range entries {
				entries[i] = searchTestEntry(fmt.Sprintf("d%03d", i), true)
			}
			searchReply(w, entries...)
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "missing", Kind: "all", Recursive: true})
		if err != nil || result.Limit != "directories" || calls.Load() != 500 {
			t.Fatal(result, err, calls.Load())
		}
	})
	t.Run("partial-permission", func(t *testing.T) {
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			if dir != "" {
				w.WriteHeader(403)
				json.NewEncoder(w).Encode(map[string]any{"error": "secret provider text"})
				return
			}
			searchReply(w, searchTestEntry("hit", false), searchTestEntry("restricted", true))
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "hit", Kind: "all", Recursive: true})
		if err != nil || result.Phase != "partial" || result.Matched != 1 || result.FailedDirectories != 1 {
			t.Fatal(result, err)
		}
	})
	t.Run("stop-rate-limit", func(t *testing.T) {
		var calls atomic.Int32
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			calls.Add(1)
			if dir != "" {
				w.WriteHeader(429)
				json.NewEncoder(w).Encode(map[string]any{"error": "private"})
				return
			}
			searchReply(w, searchTestEntry("one", true), searchTestEntry("two", true))
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "hit", Kind: "all", Recursive: true})
		if err != nil || result.Limit != "service" || calls.Load() != 2 {
			t.Fatal(result, err, calls.Load())
		}
	})
	t.Run("stop-changed-credentials", func(t *testing.T) {
		var calls atomic.Int32
		s := searchTestService(t, func(w http.ResponseWriter, r *http.Request, dir string) {
			calls.Add(1)
			if dir != "" {
				w.WriteHeader(401)
				json.NewEncoder(w).Encode(map[string]any{"error": "private"})
				return
			}
			searchReply(w, searchTestEntry("one", true), searchTestEntry("two", true))
		})
		result, err := s.SearchRemote(RemoteSearchRequest{ProfileID: "search-profile", Query: "hit", Kind: "all", Recursive: true})
		if err != nil || result.Limit != "service" || calls.Load() != 2 {
			t.Fatal(result, err, calls.Load())
		}
	})
}

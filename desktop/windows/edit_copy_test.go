package desktop

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestWebDAVEditCopyPreservesBothVersionsWhenPutRaces(t *testing.T) {
	const remote = "子目录/项目 100%.txt"
	const decoded = "/dav base/" + remote
	var backend sync.Mutex
	data, tag := "original", `"v1"`
	race, headIgnoring, weak := false, false, false
	puts, denied := 0, 0
	var ignoreProbe atomic.Bool
	server := httptest.NewServer(withEditProbe(&ignoreProbe, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backend.Lock()
		defer backend.Unlock()
		if r.URL.Path != decoded || r.URL.RawQuery != "" {
			t.Errorf("unexpected target path %#v", r.URL)
			http.Error(w, "path", http.StatusNotFound)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "fixture" || pass != "demonstration" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPut {
			puts++
			if race {
				race = false
				data, tag = "changed between HEAD and PUT", `"race"`
			}
		}
		if condition := r.Header.Get("If-Match"); condition != "" && condition != tag && !(headIgnoring && r.Method == http.MethodHead) {
			if r.Method == http.MethodPut {
				denied++
			}
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.Header().Set("ETag", tag)
		if weak && r.Method == http.MethodGet {
			w.Header().Set("ETag", "W/"+tag)
		}
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			_, _ = io.WriteString(w, data)
		case http.MethodPut:
			if r.Header.Get("If-Match") == "" {
				t.Error("unconditional PUT attempted")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data, tag = string(body), `"v2"`
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method", http.StatusMethodNotAllowed)
		}
	})))
	defer server.Close()

	choose := func(target string) func(string) (string, error) {
		return func(name string) (string, error) {
			if name != "项目 100%.txt" {
				t.Errorf("invalid native dialog name %q", name)
			}
			return target, nil
		}
	}
	profile := Profile{ID: "fixture", Name: "fixture", URL: server.URL + "/dav%20base/", User: "fixture", Password: "demonstration", Drive: "W:"}
	first, second := filepath.Join(t.TempDir(), "第一份.txt"), filepath.Join(t.TempDir(), "第二份.txt")
	a := &DesktopService{dir: t.TempDir(), profiles: []Profile{profile}, chooseMountedFile: choose(first)}
	b := &DesktopService{dir: t.TempDir(), profiles: []Profile{profile}, chooseMountedFile: choose(second)}
	for _, service := range []*DesktopService{a, b} {
		if _, err := service.StartEditCopy(profile.ID, remote); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(first); err != nil || string(got) != "original" {
		t.Fatal("downloaded copy differs", err)
	}
	if err := os.WriteFile(first, []byte("edited by A"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("edited by B"), 0600); err != nil {
		t.Fatal(err)
	}

	// Reopen the record through another instance to exercise DPAPI persistence.
	reopened := &DesktopService{dir: a.dir, profiles: a.profiles}
	if edit, err := reopened.EditCopy(); err != nil || edit == nil || edit.Local != first {
		t.Fatal("no edit record after restart", err)
	}
	if err := reopened.CommitEditCopy(); err != nil {
		t.Fatal(err)
	}
	if err := b.CommitEditCopy(); !errors.Is(err, errEditCopyConflict) {
		t.Fatal("stale copy not rejected at HEAD", err)
	}
	backend.Lock()
	if data != "edited by A" || puts != 1 {
		t.Errorf("different server bytes or unexpected PUT: %q, %d", data, puts)
	}
	backend.Unlock()
	if got, err := os.ReadFile(second); err != nil || string(got) != "edited by B" {
		t.Fatal("conflict changed the second local copy", err)
	}
	if err := b.ForgetEditCopy(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(second); err != nil || string(got) != "edited by B" {
		t.Fatal("ending the record removed the local copy", err)
	}

	third := filepath.Join(t.TempDir(), "第三份.txt")
	b.chooseMountedFile = choose(third)
	if _, err := b.StartEditCopy(profile.ID, remote); err != nil {
		t.Fatal(err)
	}
	backend.Lock()
	race = true
	backend.Unlock()
	if err := b.CommitEditCopy(); !errors.Is(err, errEditCopyConflict) {
		t.Fatal("a concurrent PUT after HEAD was not rejected", err)
	}
	backend.Lock()
	if data != "changed between HEAD and PUT" || denied != 1 || puts != 2 {
		t.Errorf("PUT did not preserve the later remote bytes: %q, %d denied, %d calls", data, denied, puts)
	}
	backend.Unlock()
	if err := b.ForgetEditCopy(); err != nil {
		t.Fatal(err)
	}

	unpublished := filepath.Join(t.TempDir(), "必须不存在.txt")
	b.chooseMountedFile = choose(unpublished)
	backend.Lock()
	weak = true
	backend.Unlock()
	if _, err := b.StartEditCopy(profile.ID, remote); !errors.Is(err, errEditCopyUnsupported) {
		t.Fatal("weak tag accepted", err)
	}
	backend.Lock()
	weak, headIgnoring = false, true
	backend.Unlock()
	if _, err := b.StartEditCopy(profile.ID, remote); !errors.Is(err, errEditCopyUnsupported) {
		t.Fatal("ignored precondition accepted", err)
	}
	if _, err := os.Stat(unpublished); !os.IsNotExist(err) {
		t.Fatal("unsupported server published an edit copy", err)
	}

	backend.Lock()
	headIgnoring = false
	backend.Unlock()
	ignoreProbe.Store(true)
	if _, err := b.StartEditCopy(profile.ID, remote); err != nil {
		t.Fatal("conditional HEAD should pass before the PUT check", err)
	}
	if err := b.CommitEditCopy(); !errors.Is(err, errEditCopyUnsupported) {
		t.Fatal("a server that ignores If-Match on PUT was accepted", err)
	}
	backend.Lock()
	defer backend.Unlock()
	if data != "changed between HEAD and PUT" || puts != 2 {
		t.Errorf("incompatible server received original PUT: %q / %d calls", data, puts)
	}
}

func TestWebDAVEditCopyKeepsLocalFileWhenPutRedirects(t *testing.T) {
	const tag = `"expected"`
	sinkRequests := make(chan struct{}, 1)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case sinkRequests <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()
	server := httptest.NewServer(withEditProbe(nil, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.Header().Set("Location", sink.URL)
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		if condition := r.Header.Get("If-Match"); condition != "" && condition != tag {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.Header().Set("ETag", tag)
		_, _ = io.WriteString(w, "remote file")
	})))
	defer server.Close()
	profile := Profile{ID: "fixture", URL: server.URL, Drive: "W:"}
	local := filepath.Join(t.TempDir(), "文档.txt")
	service := &DesktopService{
		dir: t.TempDir(), profiles: []Profile{profile},
		chooseMountedFile: func(string) (string, error) { return local, nil },
	}
	if err := os.WriteFile(local, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartEditCopy(profile.ID, "文档.txt"); !errors.Is(err, errMountedSaveExists) {
		t.Fatal("existing destination was not rejected", err)
	}
	if got, err := os.ReadFile(local); err != nil || string(got) != "existing" {
		t.Fatal("existing destination changed", err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartEditCopy(profile.ID, "文档.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := service.CommitEditCopy(); err == nil {
		t.Fatal("redirect treated as committed")
	}
	select {
	case <-sinkRequests:
		t.Fatal("PUT redirected")
	default:
	}
	if status, err := service.EditCopy(); err != nil || status == nil || status.Local != local {
		t.Fatal("failed submission lost its record", err)
	}
	if got, err := os.ReadFile(local); err != nil || string(got) != "edited" {
		t.Fatal("edited copy changed", err)
	}
}

func withEditProbe(ignore, denyCleanup *atomic.Bool, next http.Handler) http.Handler {
	files := make(map[string]string)
	var mu sync.Mutex
	const tag = `"probe-tag"`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(path.Base(r.URL.Path), "WebDAVMount-check-") {
			next.ServeHTTP(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		existing, exists := files[r.URL.Path]
		switch r.Method {
		case http.MethodPut:
			if r.Header.Get("If-None-Match") == "*" && exists {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			if condition := r.Header.Get("If-Match"); condition != "" && (!exists || condition != tag) && (ignore == nil || !ignore.Load()) {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			content, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			files[r.URL.Path] = string(content)
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", tag)
			_, _ = io.WriteString(w, existing)
		case http.MethodDelete:
			if denyCleanup != nil && denyCleanup.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			delete(files, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func TestWebDAVEditCopyStopsWhenProbeCleanupFails(t *testing.T) {
	var denied atomic.Bool
	denied.Store(true)
	const tag = `"expected"`
	puts := make(chan struct{}, 1)
	server := httptest.NewServer(withEditProbe(nil, &denied, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			puts <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if condition := r.Header.Get("If-Match"); condition != "" && condition != tag {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.Header().Set("ETag", tag)
		_, _ = io.WriteString(w, "remote file")
	})))
	defer server.Close()
	profile := Profile{ID: "fixture", URL: server.URL, Drive: "W:"}
	local := filepath.Join(t.TempDir(), "资料.txt")
	service := &DesktopService{
		dir: t.TempDir(), profiles: []Profile{profile},
		chooseMountedFile: func(string) (string, error) { return local, nil },
	}
	if _, err := service.StartEditCopy(profile.ID, "资料.txt"); err != nil {
		t.Fatal(err)
	}
	err := service.CommitEditCopy()
	if err == nil || !strings.Contains(err.Error(), "WebDAVMount-check-") {
		t.Fatal("failed cleanup was not reported", err)
	}
	select {
	case <-puts:
		t.Fatal("original was written even though the check file remains")
	default:
	}
	if edit, err := service.EditCopy(); err != nil || edit == nil {
		t.Fatal("failed cleanup lost the edit record", err)
	}
}

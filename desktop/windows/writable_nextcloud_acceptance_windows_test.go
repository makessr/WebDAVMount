package desktop

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"webdavmount/internal/providers"
)

func TestNextcloudWriteConditions(t *testing.T) {
	endpoint := os.Getenv("WEBDAVMOUNT_NEXTCLOUD_FIXTURE_URL")
	if endpoint == "" {
		t.Skip("requires a disposable Nextcloud fixture")
	}
	root, err := url.Parse(endpoint)
	if err != nil || root.Scheme != "http" || root.Hostname() != "127.0.0.1" || root.Port() == "" ||
		root.User != nil || root.RawQuery != "" || root.Fragment != "" || root.Path != "/remote.php/dav/files/fixture/" {
		t.Fatal("expected a disposable loopback Nextcloud fixture")
	}
	password := os.Getenv("WEBDAVMOUNT_NEXTCLOUD_FIXTURE_PASSWORD")
	if password == "" {
		t.Fatal("missing disposable fixture credentials")
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	type result struct {
		status int
		header http.Header
		body   string
		err    error
	}
	request := func(method, path, content string, headers http.Header) result {
		req, err := http.NewRequest(method, root.JoinPath(path).String(), strings.NewReader(content))
		if err != nil {
			return result{err: err}
		}
		req.SetBasicAuth("fixture", password)
		for key, values := range headers {
			req.Header[key] = values
		}
		resp, err := client.Do(req)
		if err != nil {
			return result{err: err}
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return result{resp.StatusCode, resp.Header, string(body), err}
	}
	updated := func(r result) bool {
		return r.err == nil && (r.status == 200 || r.status == 201 || r.status == 204)
	}
	const dir, file = "mountbridge-write-validation", "mountbridge-write-validation/protected.txt"
	if r := request("MKCOL", dir, "", nil); r.err != nil || r.status != http.StatusCreated {
		t.Fatalf("fixture directory creation failed: %d %v", r.status, r.err)
	}
	t.Cleanup(func() { request(http.MethodDelete, dir, "", nil) })
	created := request(http.MethodPut, file, "initial body", http.Header{"If-None-Match": {"*"}})
	tag := created.header.Get("ETag")
	if !updated(created) || len(tag) < 3 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		t.Fatalf("initial conditional PUT did not return a strong ETag: %d %v", created.status, created.err)
	}
	for _, condition := range []http.Header{{"If-Match": {`"stale-fixture-etag"`}}, {"If-None-Match": {"*"}}} {
		r := request(http.MethodPut, file, "must be rejected", condition)
		if r.err != nil || r.status != http.StatusPreconditionFailed {
			t.Errorf("server did not enforce %v: %d %v", condition, r.status, r.err)
		}
	}
	r := request(http.MethodGet, file, "", nil)
	if r.err != nil || r.status != http.StatusOK || r.body != "initial body" {
		t.Fatal("conditional rejections did not preserve the fixture file")
	}
	t.Run("two writers", func(t *testing.T) {
		type writerResult struct {
			result
			content string
		}
		start := make(chan struct{})
		out := make(chan writerResult, 2)
		for _, content := range []string{"first concurrent write", "second concurrent write"} {
			go func() {
				<-start
				out <- writerResult{request(http.MethodPut, file, content, http.Header{"If-Match": {tag}}), content}
			}()
		}
		close(start)
		winner := ""
		var statuses []int
		for range 2 {
			r := <-out
			statuses = append(statuses, r.status)
			switch {
			case updated(r.result):
				if winner != "" {
					t.Error("both writers with the same precondition succeeded")
				}
				winner = r.content
			case r.err != nil || (r.status != http.StatusPreconditionFailed && r.status != http.StatusLocked):
				t.Errorf("unexpected competing write response: %d %v", r.status, r.err)
			}
		}
		if winner == "" {
			// Nextcloud may reject both simultaneous writes with its lock.
			// In that case neither request may modify the original object.
			winner = "initial body"
			t.Logf("neither concurrent writer was admitted (HTTP %v)", statuses)
		}
		r := request(http.MethodGet, file, "", nil)
		if r.err != nil || r.status != http.StatusOK || r.body != winner {
			t.Fatalf("server returned the wrong content after concurrent HTTP %v: GET %d, %v", statuses, r.status, r.err)
		}
	})
	if os.Getenv("WEBDAVMOUNT_NEXTCLOUD_MUTATION_PROBE") == "1" {
		create := func(t *testing.T, path, contents string) string {
			t.Helper()
			r := request(http.MethodPut, path, contents, http.Header{"If-None-Match": {"*"}})
			tag := r.header.Get("ETag")
			if !updated(r) || tag == "" {
				t.Fatalf("could not create disposable object: HTTP %d, %v", r.status, r.err)
			}
			return tag
		}
		assertFile := func(t *testing.T, path, want string) {
			t.Helper()
			r := request(http.MethodGet, path, "", nil)
			if r.err != nil || r.status != http.StatusOK || r.body != want {
				t.Fatalf("disposable file content changed: HTTP %d, %v", r.status, r.err)
			}
		}
		const stale = `"obsolete-fixture"`
		t.Run("conditional DELETE", func(t *testing.T) {
			const path, contents = dir + "/delete.txt", "delete fixture"
			tag := create(t, path, contents)
			r := request(http.MethodDelete, path, "", http.Header{"If-Match": {stale}})
			if r.err != nil || r.status != http.StatusPreconditionFailed {
				t.Fatalf("stale DELETE expected HTTP 412, got HTTP %d, %v", r.status, r.err)
			}
			assertFile(t, path, contents)
			r = request(http.MethodDelete, path, "", http.Header{"If-Match": {tag}})
			if !updated(r) || request(http.MethodGet, path, "", nil).status != http.StatusNotFound {
				t.Fatalf("matching DELETE did not remove the fixture: HTTP %d, %v", r.status, r.err)
			}
		})
		t.Run("conditional MOVE to absent target", func(t *testing.T) {
			const source, target, occupied = dir + "/move.txt", dir + "/new-name.txt", dir + "/occupied.txt"
			tag := create(t, source, "move fixture")
			create(t, occupied, "existing target")
			for _, trial := range []struct {
				target, tag string
			}{{target, stale}, {occupied, tag}} {
				r := request("MOVE", source, "", http.Header{
					"Destination": {root.JoinPath(trial.target).String()}, "Overwrite": {"F"}, "If-Match": {trial.tag},
				})
				if r.err != nil || r.status != http.StatusPreconditionFailed {
					t.Fatalf("MOVE to %s expected HTTP 412, got HTTP %d, %v", trial.target, r.status, r.err)
				}
				assertFile(t, source, "move fixture")
				assertFile(t, occupied, "existing target")
				if r := request(http.MethodGet, target, "", nil); r.status != http.StatusNotFound {
					t.Fatal("a rejected move created a destination")
				}
			}
			r := request("MOVE", source, "", http.Header{
				"Destination": {root.JoinPath(target).String()}, "Overwrite": {"F"}, "If-Match": {tag},
			})
			if !updated(r) || request(http.MethodGet, source, "", nil).status != http.StatusNotFound {
				t.Fatalf("matching MOVE did not remove the source: HTTP %d, %v", r.status, r.err)
			}
			assertFile(t, target, "move fixture")
		})
		t.Run("MOVE replacing a changed target", func(t *testing.T) {
			const source, target = dir + "/editor.tmp", dir + "/document.txt"
			sourceTag := create(t, source, "editor output")
			targetTag := create(t, target, "other writer")
			to := root.JoinPath(target).String()
			headers := http.Header{"Destination": {to}, "Overwrite": {"T"}, "If-Match": {sourceTag}}
			headers.Set("If", "<"+to+"> (["+stale+"])")
			r := request("MOVE", source, "", headers)
			if r.err != nil || r.status != http.StatusPreconditionFailed {
				t.Fatalf("replacing a changed target expected HTTP 412, got HTTP %d, %v", r.status, r.err)
			}
			assertFile(t, source, "editor output")
			assertFile(t, target, "other writer")
			headers.Set("If", "<"+to+"> (["+targetTag+"])")
			r = request("MOVE", source, "", headers)
			if !updated(r) || request(http.MethodGet, source, "", nil).status != http.StatusNotFound {
				t.Fatalf("replacement with the current target validator failed: HTTP %d, %v", r.status, r.err)
			}
			assertFile(t, target, "editor output")
		})
		t.Run("two concurrent replacements", func(t *testing.T) {
			const target = dir + "/shared-target.txt"
			targetTag := create(t, target, "original target")
			type replacement struct {
				path, body, tag string
			}
			writers := []replacement{
				{path: dir + "/first.tmp", body: "first editor"},
				{path: dir + "/second.tmp", body: "second editor"},
			}
			for i := range writers {
				writers[i].tag = create(t, writers[i].path, writers[i].body)
			}
			to := root.JoinPath(target).String()
			type outcome struct {
				replacement
				result
			}
			start := make(chan struct{})
			outcomes := make(chan outcome, len(writers))
			for _, writer := range writers {
				go func() {
					<-start
					r := request("MOVE", writer.path, "", http.Header{
						"Destination": {to}, "Overwrite": {"T"}, "If-Match": {writer.tag},
						"If": {"<" + to + "> ([" + targetTag + "])"},
					})
					outcomes <- outcome{writer, r}
				}()
			}
			close(start)
			expected, successes := "original target", 0
			for range writers {
				got := <-outcomes
				t.Logf("conditional replacement HTTP %d", got.status)
				if updated(got.result) {
					successes++
					expected = got.replacement.body
					continue
				}
				if got.err != nil || (got.status != http.StatusPreconditionFailed && got.status != http.StatusLocked) {
					t.Fatalf("unexpected conditional replacement response HTTP %d: %v", got.status, got.err)
				}
				assertFile(t, got.path, got.replacement.body)
			}
			if successes > 1 {
				t.Fatal("both operations replaced the same observed destination")
			}
			assertFile(t, target, expected)
		})
		return
	}
	if engine := os.Getenv("WEBDAVMOUNT_COLLECTION_ENGINE"); engine != "" {
		if os.Getenv("WEBDAVMOUNT_NEXTCLOUD_FILE_WRITE_TEST") == "1" {
			t.Run("dedicated Nextcloud file write and recovery", func(t *testing.T) {
				origin := &url.URL{Scheme: root.Scheme, Host: root.Host}
				proxy := httputil.NewSingleHostReverseProxy(origin)
				firstPut, finishFirstPut := make(chan struct{}), make(chan struct{})
				var viewedFirst atomic.Bool
				var releaseOnce sync.Once
				releaseFirst := func() { releaseOnce.Do(func() { close(finishFirstPut) }) }
				proxy.ModifyResponse = func(resp *http.Response) error {
					r := resp.Request
					if strings.HasSuffix(r.URL.Path, "/from-winfsp.txt") {
						t.Logf("fixture %s HTTP %d If-Match=%q If-None-Match=%q ETag=%q", r.Method, resp.StatusCode,
							r.Header.Get("If-Match"), r.Header.Get("If-None-Match"), resp.Header.Get("ETag"))
						if r.Method == http.MethodPut && resp.StatusCode == http.StatusCreated && viewedFirst.CompareAndSwap(false, true) {
							close(firstPut)
							select {
							case <-finishFirstPut:
							case <-r.Context().Done():
							}
						}
					}
					return nil
				}
				var protectedMutations, directoryMutations atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == "MOVE" || r.Method == "PROPPATCH" || r.Method == http.MethodDelete && !strings.Contains(r.URL.Path, "/WebDAVMount-check-") {
						protectedMutations.Add(1)
					}
					if (r.Method == "MOVE" || r.Method == http.MethodDelete) && strings.TrimSuffix(r.URL.Path, "/") == root.Path+dir {
						directoryMutations.Add(1)
					}
					// Preserve the same origin in the disposable reverse-proxy fixture.
					if destination := r.Header.Get("Destination"); destination != "" {
						u, err := url.Parse(destination)
						if err != nil || u.Host != r.Host {
							w.WriteHeader(http.StatusBadRequest)
							return
						}
						u.Host = origin.Host
						r.Header.Set("Destination", u.String())
					}
					r.Host = origin.Host
					proxy.ServeHTTP(w, r)
				}))
				defer server.Close()
				defer releaseFirst()
				drives, err := connectionCopyDrives(nil)
				if err != nil || len(drives) == 0 {
					t.Fatal("requires an unused drive letter", err)
				}
				service, err := newDesktop(t.TempDir(), engine)
				if err != nil {
					t.Fatal(err)
				}
				defer service.close()
				p, err := service.Save(Profile{Provider: providers.Nextcloud, Name: "Nextcloud fixture",
					URL: server.URL + root.Path, User: "fixture", Password: password, Drive: drives[0]})
				if err != nil {
					t.Fatal(err)
				}
				state, err := service.Snapshot()
				if err != nil || state["nextcloudFileWrite"] != true {
					t.Fatal("the desktop did not expose the Nextcloud writeback capability", err)
				}
				fileOperations := state["nextcloudFileOperations"] == true
				const landing, occupied, deleteFile = dir + "/landing", dir + "/occupied.txt", dir + "/delete-through-drive.txt"
				if fileOperations {
					if r := request("MKCOL", landing, "", nil); !updated(r) {
						t.Fatal("could not create the destination directory", r.status)
					}
					for _, file := range []string{occupied, deleteFile} {
						if r := request(http.MethodPut, file, "independent fixture", nil); !updated(r) {
							t.Fatal("could not create the independent fixture", r.status)
						}
					}
				}
				path := func(name string) string { return filepath.Join(p.Drive+`\`, name) }
				if err := service.Mount(p.ID); err != nil {
					t.Fatal(err)
				}
				const newFile = dir + "/from-winfsp.txt"
				if err := os.WriteFile(path(newFile), []byte("must stay read-only"), 0600); err == nil {
					t.Fatal("the default mount enabled writes")
				}
				if err := service.Unmount(p.ID); err != nil {
					t.Fatal(err)
				}
				if err := service.MountWritable(p.ID); err != nil {
					t.Fatal(err)
				}
				const initial = "created via Nextcloud writeback"
				if err := os.WriteFile(path(newFile), []byte(initial), 0600); err != nil {
					t.Fatal(err)
				}
				select {
				case <-firstPut:
				case <-time.After(45 * time.Second):
					t.Fatal("Nextcloud did not receive the first create")
				}
				if err := os.WriteFile(path(newFile), []byte("would interrupt the first commit"), 0600); err == nil {
					t.Fatal("reopening a file interrupted its active writeback")
				}
				releaseFirst()
				waitWritableCondition(t, "Nextcloud create", func() bool {
					r := request(http.MethodGet, newFile, "", nil)
					view, _ := service.Snapshot()
					status, _ := view["writableStatus"].(writableStatus)
					return r.err == nil && r.status == http.StatusOK && r.body == initial &&
						status.Known && status.Queued == 0 && status.Uploading == 0 && status.Errors == 0
				})
				const changed = "changed via Nextcloud writeback"
				if err := os.WriteFile(path(newFile), []byte(changed), 0600); err != nil {
					t.Fatal(err)
				}
				waitWritableCondition(t, "Nextcloud existing-file update", func() bool {
					r := request(http.MethodGet, newFile, "", nil)
					view, _ := service.Snapshot()
					status, _ := view["writableStatus"].(writableStatus)
					return r.err == nil && r.status == http.StatusOK && r.body == changed &&
						status.Known && status.Queued == 0 && status.Uploading == 0 && status.Errors == 0
				})
				if fileOperations {
					if err := os.Rename(path(newFile), path(occupied)); err == nil {
						t.Fatal("Nextcloud overrode an occupied target from the mount")
					}
					if r := request(http.MethodGet, occupied, "", nil); r.status != http.StatusOK || r.body != "independent fixture" {
						t.Fatal("the occupied target changed")
					}
					const renamed = dir + "/renamed.txt"
					const moved = landing + "/from-winfsp.txt"
					for _, paths := range [][2]string{{newFile, renamed}, {renamed, moved}, {moved, newFile}} {
						if err := os.Rename(path(paths[0]), path(paths[1])); err != nil {
							t.Fatalf("protected Nextcloud rename from %s to %s failed: %v", paths[0], paths[1], err)
						}
						if r := request(http.MethodGet, paths[1], "", nil); r.status != http.StatusOK || r.body != changed {
							t.Fatal("the remote move did not preserve the file")
						}
						if r := request(http.MethodGet, paths[0], "", nil); r.status != http.StatusNotFound {
							t.Fatal("the source still exists after a successful move")
						}
					}
					if err := os.Remove(path(deleteFile)); err != nil {
						t.Fatal("the mount did not accept protected file deletion", err)
					}
					waitWritableCondition(t, "confirmed Nextcloud delete", func() bool {
						view, _ := service.Snapshot()
						status, _ := view["writableStatus"].(writableStatus)
						return status.Delete.Confirmed == 1 &&
							request(http.MethodGet, deleteFile, "", nil).status == http.StatusNotFound
					})
				} else {
					if err := os.Rename(path(newFile), path(dir+"/renamed.txt")); err == nil {
						t.Fatal("legacy Nextcloud file-only mount accepted rename")
					}
					if err := os.Remove(path(newFile)); !errors.Is(err, os.ErrPermission) {
						t.Fatal("legacy Nextcloud mount did not reject removal as a permission error", err)
					}
				}
				if err := os.Rename(path(dir), path(dir+"-renamed")); err == nil {
					t.Fatal("Nextcloud file-only mount accepted directory rename")
				}
				if directoryMutations.Load() != 0 || !fileOperations && protectedMutations.Load() != 0 {
					t.Fatal("mount sent an unsupported remote mutation")
				}
				edit, err := os.OpenFile(path(newFile), os.O_WRONLY|os.O_TRUNC, 0600)
				if err != nil {
					t.Fatal(err)
				}
				defer edit.Close()
				const unsent, competitor = "local edit to preserve", "new remote revision"
				if _, err := io.WriteString(edit, unsent); err != nil {
					t.Fatal(err)
				}
				if r := request(http.MethodPut, newFile, competitor, nil); !updated(r) {
					t.Fatal("could not seed the concurrent edit")
				}
				if err := edit.Close(); err != nil {
					t.Fatal(err)
				}
				waitWritableCondition(t, "Nextcloud writeback conflict", func() bool {
					view, _ := service.Snapshot()
					status, _ := view["writableStatus"].(writableStatus)
					return status.Conflicts > 0
				})
				if err := service.Unmount(p.ID); !errors.Is(err, errWritableUploads) {
					t.Fatal("pending edit did not prevent unmount", err)
				}
				if err := service.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				<-service.done
				if err := service.MountWritable(p.ID); err != nil {
					t.Fatal("recovery did not mount the original session", err)
				}
				archivePath := filepath.Join(t.TempDir(), "recovered.zip")
				service.chooseMountedArchive = func(string) (string, error) { return archivePath, nil }
				export, err := service.ExportWritableCache()
				if err != nil || export == nil || export.Files != 1 {
					t.Fatalf("could not export the local edit: %+v, %v", export, err)
				}
				if got := readWritebackZip(t, archivePath)["文件/"+newFile]; got != unsent {
					t.Fatalf("recovery export contained different data: %q", got)
				}
				if r := request(http.MethodGet, newFile, "", nil); r.err != nil || r.status != http.StatusOK || r.body != competitor {
					t.Fatal("the competing remote edit was overwritten")
				}
			})
			return
		}
		t.Run("WinFsp rejects an unenforced lock", func(t *testing.T) {
			origin := &url.URL{Scheme: root.Scheme, Host: root.Host}
			proxy := httputil.NewSingleHostReverseProxy(origin)
			direct := proxy.Director
			proxy.Director = func(r *http.Request) {
				direct(r)
				r.Host = origin.Host
			}
			var lockStatus, probeStatus, directoryMoves atomic.Int32
			var probePath atomic.Value
			proxy.ModifyResponse = func(resp *http.Response) error {
				r := resp.Request
				if r.Method == "LOCK" {
					lockStatus.Store(int32(resp.StatusCode))
				}
				if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/WebDAVMount-lock-check-") {
					probePath.Store(strings.TrimPrefix(r.URL.Path, root.Path))
					probeStatus.Store(int32(resp.StatusCode))
				}
				if r.Method == "MOVE" {
					directoryMoves.Add(1)
				}
				return nil
			}
			server := httptest.NewServer(proxy)
			defer server.Close()
			drives, err := connectionCopyDrives(nil)
			if err != nil || len(drives) == 0 {
				t.Fatal("requires an unused drive letter", err)
			}
			service, err := newDesktop(t.TempDir(), engine)
			if err != nil {
				t.Fatal(err)
			}
			defer service.close()
			profile, err := service.Save(Profile{
				Name: "Nextcloud lock fixture", URL: server.URL + root.Path,
				User: "fixture", Password: password, Drive: drives[0],
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := service.MountWritable(profile.ID); err != nil {
				t.Fatal(err)
			}
			drive := profile.Drive + `\`
			const contents = "written through the WinFsp mount"
			if err := os.WriteFile(filepath.Join(drive, file), []byte(contents), 0600); err != nil {
				t.Fatal("ordinary write through the mount failed", err)
			}
			waitWritableCondition(t, "Nextcloud writeback", func() bool {
				got := request(http.MethodGet, file, "", nil)
				return got.err == nil && got.status == http.StatusOK && got.body == contents
			})
			const target = dir + "-moved"
			waitWritableCondition(t, "blocked Nextcloud rename", func() bool {
				err := os.Rename(filepath.Join(drive, dir), filepath.Join(drive, target))
				if err == nil {
					t.Fatal("mount allowed directory rename without an enforced lock")
				}
				return lockStatus.Load() != 0
			})
			t.Logf("Nextcloud lock HTTP %d, tokenless child PUT HTTP %d (0 means not sent)", lockStatus.Load(), probeStatus.Load())
			if directoryMoves.Load() != 0 {
				t.Fatal("mount sent a remote MOVE after the child lock check")
			}
			if path, ok := probePath.Load().(string); ok {
				if got := request(http.MethodGet, path, "", nil); got.status != http.StatusNotFound || got.err != nil {
					t.Fatal("the disposable lock probe remained on the server")
				}
			}
			if got := request(http.MethodGet, file, "", nil); got.status != http.StatusOK || got.err != nil || got.body != contents {
				t.Fatal("the source file was not preserved")
			}
			if got := request("PROPFIND", target, "", http.Header{"Depth": {"0"}}); got.status != http.StatusNotFound || got.err != nil {
				t.Fatal("the target directory did not remain absent")
			}
		})
		return
	}
	t.Run("directory lock", func(t *testing.T) {
		lock := request("LOCK", dir, `<?xml version="1.0" encoding="utf-8"?><d:lockinfo xmlns:d="DAV:"><d:lockscope><d:exclusive/></d:lockscope><d:locktype><d:write/></d:locktype></d:lockinfo>`,
			http.Header{"Depth": {"infinity"}, "Timeout": {"Second-30"}, "If-Match": {"*"}, "Content-Type": {"application/xml"}})
		if lock.err != nil {
			t.Fatal("deep lock capability check failed", lock.err)
		}
		token := lock.header.Get("Lock-Token")
		if token != "" {
			t.Cleanup(func() { request("UNLOCK", dir, "", http.Header{"Lock-Token": {token}}) })
		}
		var discovery struct {
			Depth string `xml:"DAV: lockdiscovery>activelock>depth"`
		}
		parseErr := xml.Unmarshal([]byte(lock.body), &discovery)
		if token == "" || !updated(lock) || parseErr != nil || discovery.Depth != "infinity" {
			t.Fatalf("server did not provide an exclusive deep lock (HTTP %d, depth %q)", lock.status, discovery.Depth)
		}
		mutation := request(http.MethodPut, file, "child write without lock token", nil)
		if mutation.err != nil || mutation.status != http.StatusLocked {
			t.Errorf("deep lock did not block child writes without its token: %d %v", mutation.status, mutation.err)
		}
	})
}

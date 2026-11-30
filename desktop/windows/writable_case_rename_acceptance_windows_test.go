package desktop

import (
	"crypto/sha256"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestProtectedCaseRenameWinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_DELETE_ENGINE")
	if engine == "" {
		t.Skip("requires the isolated file operation engine")
	}
	for _, variant := range []struct {
		name       string
		foldsNames bool
	}{
		{name: "case sensitive"},
		{name: "case insensitive", foldsNames: true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			files := map[string]string{"Report.txt": "test report", "Warm.txt": "warm report"}
			if !variant.foldsNames {
				files["Version.txt"] = "before remote edit"
				files["exists.txt"] = "source"
				files["EXISTS.txt"] = "target"
			}
			var lock sync.Mutex
			actualMoves, versionAttempts := 0, 0
			resolve := func(name string) string {
				if variant.foldsNames {
					for key := range files {
						if strings.EqualFold(key, name) {
							return key
						}
					}
				}
				return name
			}
			tag := func(value string) string { return fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(value))) }
			modified := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				lock.Lock()
				defer lock.Unlock()
				if !strings.HasPrefix(r.URL.Path, "/dav/") {
					w.WriteHeader(404)
					return
				}
				name := strings.TrimPrefix(r.URL.Path, "/dav/")
				actual := resolve(name)
				value, exists := files[actual]
				switch r.Method {
				case "PROPFIND":
					if name != "" && !exists {
						w.WriteHeader(404)
						return
					}
					w.Header().Set("Content-Type", "application/xml")
					w.WriteHeader(207)
					_, _ = io.WriteString(w, "<multistatus xmlns=\"DAV:\">")
					respond := func(key, data string) {
						kind := "<resourcetype/>"
						etag := "<getetag>" + html.EscapeString(tag(data)) + "</getetag>"
						if key == "" {
							kind = "<resourcetype><collection/></resourcetype>"
							etag = ""
						}
						href := "/dav/" + url.PathEscape(key)
						_, _ = fmt.Fprintf(w, "<response><href>%s</href><propstat><prop>%s%s<getcontentlength>%d</getcontentlength><getlastmodified>%s</getlastmodified></prop><status>HTTP/1.1 200 OK</status></propstat></response>", html.EscapeString(href), kind, etag, len(data), modified.Format(http.TimeFormat))
					}
					respond(actual, value)
					if name == "" && r.Header.Get("Depth") == "1" {
						keys := make([]string, 0, len(files))
						for key := range files {
							keys = append(keys, key)
						}
						sort.Strings(keys)
						for _, key := range keys {
							respond(key, files[key])
						}
					}
					_, _ = io.WriteString(w, "</multistatus>")
				case http.MethodGet, http.MethodHead:
					if !exists {
						w.WriteHeader(404)
						return
					}
					w.Header().Set("ETag", tag(value))
					http.ServeContent(w, r, actual, modified, strings.NewReader(value))
				case http.MethodPut:
					if exists || r.Header.Get("If-None-Match") != "*" {
						w.WriteHeader(412)
						return
					}
					body, _ := io.ReadAll(r.Body)
					files[name] = string(body)
					w.WriteHeader(201)
				case http.MethodDelete:
					if !exists {
						w.WriteHeader(404)
						return
					}
					if r.Header.Get("If-Match") != tag(value) {
						w.WriteHeader(412)
						return
					}
					delete(files, actual)
					w.WriteHeader(204)
				case "MOVE":
					if !strings.HasPrefix(strings.ToLower(name), "webdavmount-move-check-") {
						actualMoves++
					}
					dest, err := url.Parse(r.Header.Get("Destination"))
					if err != nil || dest.Host != r.Host || !strings.HasPrefix(dest.Path, "/dav/") || r.Header.Get("Overwrite") != "F" {
						t.Error("unsafe MOVE")
						w.WriteHeader(400)
						return
					}
					target := strings.TrimPrefix(dest.Path, "/dav/")
					if name == "Version.txt" {
						versionAttempts++
						if versionAttempts == 1 {
							value = "another device updated this file"
							files[name] = value
						}
					}
					if _, occupied := files[resolve(target)]; occupied || r.Header.Get("If-Match") != tag(value) {
						w.WriteHeader(412)
						return
					}
					if !exists {
						w.WriteHeader(404)
						return
					}
					delete(files, actual)
					files[target] = value
					w.WriteHeader(201)
				default:
					w.WriteHeader(405)
				}
			}))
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
			profile, err := service.Save(Profile{Name: "Case rename fixture", URL: server.URL + "/dav/", Drive: drives[0]})
			if err != nil {
				t.Fatal(err)
			}
			if err := service.MountWritable(profile.ID); err != nil {
				t.Fatal(err)
			}
			local := func(name string) string { return filepath.Join(profile.Drive+"\\", name) }
			if _, err := os.Stat(local("Report.txt")); err != nil {
				t.Fatal(err)
			}
			err = os.Rename(local("Report.txt"), local("report.txt"))
			t.Logf("Windows case-only rename: %v", err)
			if !variant.foldsNames {
				if err != nil {
					t.Fatal(err)
				}
				entries, err := os.ReadDir(profile.Drive + "\\")
				if err != nil {
					t.Fatal(err)
				}
				haveNew, haveOld := false, false
				for _, entry := range entries {
					haveNew = haveNew || entry.Name() == "report.txt"
					haveOld = haveOld || entry.Name() == "Report.txt"
				}
				if !haveNew || haveOld {
					t.Fatal("mounted directory did not show the exact new casing")
				}
				if _, err := os.ReadFile(local("Warm.txt")); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(local("Warm.txt"), local("warm.txt")); err != nil {
					t.Fatal("could not revalidate the previously cached file", err)
				}
				if bytes, err := os.ReadFile(local("warm.txt")); err != nil || string(bytes) != "warm report" {
					t.Fatal("renamed cached file returned wrong content", err)
				}
				if err := os.Rename(local("Version.txt"), local("version.txt")); err == nil {
					t.Fatal("case-only rename adopted a different source version")
				}
				if err := os.Rename(local("Version.txt"), local("version.txt")); err == nil {
					t.Fatal("case-only rename bypassed conflict protection on retry")
				}
				if err := os.Rename(local("exists.txt"), local("EXISTS.txt")); err == nil {
					t.Fatal("overwrote an existing variant")
				}
			}
			lock.Lock()
			defer lock.Unlock()
			if variant.foldsNames {
				if files["Report.txt"] != "test report" || actualMoves != 0 {
					t.Fatal("unverified case-insensitive target was changed")
				}
			} else if files["report.txt"] != "test report" || files["warm.txt"] != "warm report" || files["exists.txt"] != "source" || files["EXISTS.txt"] != "target" || actualMoves != 3 || versionAttempts != 1 || files["Version.txt"] != "another device updated this file" || files["version.txt"] != "" {
				t.Fatalf("unexpected remote case rename state, %d original moves", actualMoves)
			}
			for key := range files {
				if strings.HasPrefix(strings.ToLower(key), "webdavmount-move-check-") {
					t.Fatal("probe retained")
				}
			}
		})
	}
}

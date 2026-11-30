package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBatchInFlightCancellationKeepsOutcomeAndOtherIntent(t *testing.T) {
	drive := ""
	for c := 'Z'; c >= 'D'; c-- {
		if _, err := os.Stat(string(c) + `:\`); os.IsNotExist(err) {
			drive = string(c) + ":"
			break
		}
	}
	if drive == "" {
		t.Skip("free drive letter required for mount preflight")
	}
	for _, mount := range []bool{true, false} {
		for _, fail := range []bool{false, true} {
			name := "unmount"
			if mount {
				name = "mount"
			}
			if fail {
				name += "-failed"
			} else {
				name += "-success"
			}
			t.Run(name, func(t *testing.T) {
				entered, release := make(chan struct{}), make(chan struct{})
				var once sync.Once
				unblock := func() { once.Do(func() { close(release) }) }
				defer unblock()
				var actions atomic.Int32
				var removed, contextCancelled atomic.Bool
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path == "/mount/listmounts" {
						points := []map[string]string{}
						if !mount {
							points = append(points, map[string]string{"MountPoint": "C:", "Fs": "second:"})
							if !removed.Load() {
								points = append(points, map[string]string{"MountPoint": drive, "Fs": "first:"})
							}
						}
						json.NewEncoder(w).Encode(map[string]any{"mountPoints": points})
						return
					}
					want := "/mount/unmount"
					if mount {
						want = "/mount/mount"
					}
					if r.URL.Path != want {
						t.Errorf("unexpected action: %s", r.URL.Path)
						w.WriteHeader(500)
						return
					}
					if actions.Add(1) != 1 {
						t.Error("subsequent connection action ran")
						w.WriteHeader(500)
						return
					}
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						contextCancelled.Store(true)
						return
					}
					if fail {
						w.WriteHeader(500)
						w.Write([]byte(`{"error":"synthetic-private-response"}`))
						return
					}
					removed.Store(true)
					w.Write([]byte(`{}`))
				}))
				t.Cleanup(server.Close)
				s := &DesktopService{done: make(chan struct{}), addr: server.URL, client: server.Client(), profiles: []Profile{{ID: "first", Name: "第一个", Drive: drive, Password: "synthetic-private-password"}, {ID: "second", Name: "第二个", Drive: "C:"}, {ID: "third", Name: "第三个", Drive: "B:"}}, desired: map[string]bool{"second": true}}
				if !mount {
					s.desired["first"] = true
				}
				type outcome struct {
					report BatchReport
					err    error
				}
				done := make(chan outcome, 1)
				go func() {
					var report BatchReport
					var err error
					if mount {
						report, err = s.MountAll()
					} else {
						report, err = s.UnmountAll()
					}
					done <- outcome{report, err}
				}()
				select {
				case <-entered:
				case <-time.After(3 * time.Second):
					t.Fatal("action not entered")
				}
				s.CancelOperation()
				select {
				case <-done:
					t.Fatal("current outcome lost before native reply")
				case <-time.After(20 * time.Millisecond):
				}
				unblock()
				var got outcome
				select {
				case got = <-done:
				case <-time.After(3 * time.Second):
					t.Fatal("batch did not complete")
				}
				if got.err != nil || !got.report.Cancelled || len(got.report.Items) != 3 {
					t.Fatal(got)
				}
				want := "success"
				if fail {
					want = "failed"
				}
				if got.report.Items[0].State != want || got.report.Items[1].State != "cancelled" || got.report.Items[2].State != "cancelled" {
					t.Fatal(got.report)
				}
				if actions.Load() != 1 || contextCancelled.Load() {
					t.Fatal("cancel interrupted current request or ran later actions")
				}
				wantFirst := mount && !fail || !mount && fail
				if s.desired["first"] != wantFirst || !s.desired["second"] || s.desired["third"] {
					t.Fatal("wrong mount recovery intent", s.desired)
				}
				data, err := json.Marshal(got.report)
				if err != nil || strings.Contains(string(data), "synthetic-private") {
					t.Fatal("raw response/password exposed", err)
				}
				_, finish, err := s.beginOperation("next")
				if err != nil {
					t.Fatal("cancel left operation occupied", err)
				}
				finish()
			})
		}
	}
}

func TestBatchAmbiguousOwnershipNeverMutates(t *testing.T) {
	for _, body := range []string{`{"mountPoints":[{"MountPoint":"Z:"}]}`, `{"mountPoints":[{"MountPoint":"Z:","Fs":"first:"},{"MountPoint":"z:","Fs":"second:"}]}`} {
		var mutations atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path != "/mount/listmounts" {
				mutations.Add(1)
			}
			w.Write([]byte(body))
		}))
		s := &DesktopService{done: make(chan struct{}), addr: server.URL, client: server.Client(), profiles: []Profile{{ID: "first", Drive: "Z:"}, {ID: "second", Drive: "Y:"}}, desired: map[string]bool{"first": true, "second": true}}
		for _, action := range []func() (BatchReport, error){s.MountAll, s.UnmountAll} {
			report, err := action()
			if err != nil || len(report.Items) != 2 {
				server.Close()
				t.Fatal(report, err)
			}
			for _, item := range report.Items {
				if item.State != "failed" {
					server.Close()
					t.Fatal("ambiguous ownership accepted", report)
				}
			}
		}
		server.Close()
		if mutations.Load() != 0 || len(s.desired) != 2 || !s.desired["first"] || !s.desired["second"] {
			t.Fatal("ambiguous state modified mounts or intent")
		}
	}
}

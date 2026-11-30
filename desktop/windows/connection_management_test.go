package desktop

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConnectionManagementAutoMountAtomicAndLocal(t *testing.T) {
	s := favoriteTestService(t) // Fails immediately on any engine/network call.
	before := append([]Profile{}, s.profiles...)
	result, err := s.SetConnectionsAutoMount([]string{"two", "one"}, true)
	if err != nil || result.Changed != 2 {
		t.Fatal(result, err)
	}
	for i, p := range s.profiles {
		if !p.AutoMount {
			t.Fatal("missing enabled preference")
		}
		p.AutoMount = before[i].AutoMount
		if !reflect.DeepEqual(p, before[i]) {
			t.Fatal("metadata operation changed source connection")
		}
	}
	result, err = s.SetConnectionsAutoMount([]string{"one"}, true)
	if err != nil || result.Changed != 0 {
		t.Fatal("no-op not preserved", result, err)
	}
	file := filepath.Join(s.dir, "profiles.enc")
	baseline, _ := os.ReadFile(file)
	lock, _, err := migrationOpen(file, windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SetConnectionsAutoMount([]string{"one", "two"}, false)
	lock.Close()
	if err == nil || !s.profiles[0].AutoMount || !s.profiles[1].AutoMount {
		t.Fatal("failed save mutated live preferences")
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(baseline, after) {
		t.Fatal("failed save changed encrypted configuration")
	}
	for _, ids := range [][]string{nil, {"one", "one"}, {"missing"}, {"one", "missing"}} {
		if _, err := s.SetConnectionsAutoMount(ids, false); err == nil {
			t.Fatal("invalid selection accepted", ids)
		}
	}
}

func TestConnectionManagementDeletePreflightAndRollback(t *testing.T) {
	s := favoriteTestService(t)
	var calls []string
	mounts := `{"mountPoints":[{"MountPoint":"Z:","Fs":"one:"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/mount/listmounts" {
			w.Write([]byte(mounts))
		} else if r.URL.Path == "/config/delete" {
			w.Write([]byte(`{}`))
		} else {
			t.Error("unexpected operation", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	s.addr, s.client = server.URL, server.Client()
	if err := s.persist(s.profiles); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dir, "profiles.enc")
	baseline, _ := os.ReadFile(file)
	if _, err := s.DeleteConnections([]string{"two", "one"}); err == nil || len(s.profiles) != 2 || len(calls) != 1 {
		t.Fatal("mounted batch was partially deleted", calls, err)
	}
	mounts = `{"mountPoints":[]}`
	lock, _, err := migrationOpen(file, windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DeleteConnections([]string{"one", "two"})
	lock.Close()
	if err == nil || len(s.profiles) != 2 || len(calls) != 2 {
		t.Fatal("failed commit deleted engine configurations", calls, err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(baseline, after) {
		t.Fatal("failed delete changed source")
	}
	// The same letter belongs to a different identity. Deleting this unmounted
	// local record must not unmount or delete that other connection.
	mounts = `{"mountPoints":[{"MountPoint":"Z:","Fs":"another:"}]}`
	s.desired = map[string]bool{"one": true, "two": true}
	result, err := s.DeleteConnections([]string{"one"})
	if err != nil || result.Changed != 1 || result.Warning != "" || len(s.profiles) != 1 || s.profiles[0].ID != "two" || s.desired["one"] || !s.desired["two"] {
		t.Fatal(result, err)
	}
	for _, call := range calls {
		if call != "/mount/listmounts" && call != "/config/delete" {
			t.Fatal("delete issued remote/mount mutation", call)
		}
	}
}

func TestConnectionManagementCopyCredentialChoiceAndRollback(t *testing.T) {
	s := favoriteTestService(t)
	s.profiles[0].AutoMount, s.profiles[0].Group = true, "工作"
	s.profiles[0].DirectoryFavorites = []DirectoryFavorite{{ID: "old", Name: "根目录", Path: ""}}
	var methods []string
	var configured Profile
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.URL.Path)
		if r.URL.Path == "/config/create" {
			var input struct {
				Name       string            `json:"name"`
				Parameters map[string]string `json:"parameters"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
			}
			configured.ID, configured.Password = input.Name, input.Parameters["pass"]
		} else if r.URL.Path != "/config/delete" {
			t.Error("copy touched mounted/remote state", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	s.addr, s.client = server.URL, server.Client()
	source := s.profiles[0]
	options, err := s.ConnectionCopyOptions("one")
	if err != nil || !options.HasPassword || options.FavoriteCount != 1 || options.Group != "工作" || len(options.Drives) == 0 {
		t.Fatal(options, err)
	}
	result, err := s.CopyConnection("one", options.Name, options.Drives[0], false)
	if err != nil || result.ID == source.ID || result.Password != "" || result.AutoMount || result.Group != source.Group || configured.Password != "" {
		t.Fatal("copy exposed/copied unexpected credentials or intent", result, err)
	}
	copy := s.profiles[len(s.profiles)-1]
	if copy.Password != "" || len(copy.DirectoryFavorites) != 1 || copy.DirectoryFavorites[0].ID == "old" || !reflect.DeepEqual(source, s.profiles[0]) {
		t.Fatal("copy aliases or mutates source preferences")
	}
	options, _ = s.ConnectionCopyOptions("one")
	if _, err = s.CopyConnection("one", options.Name, options.Drives[0], true); err != nil || configured.Password != source.Password {
		t.Fatal("explicit backend credential copy failed", err)
	}
	file := filepath.Join(s.dir, "profiles.enc")
	data, _ := os.ReadFile(file)
	if bytes.Contains(data, []byte(source.Password)) {
		t.Fatal("unencrypted password")
	}
	options, _ = s.ConnectionCopyOptions("one")
	count, calls := len(s.profiles), len(methods)
	lock, _, err := migrationOpen(file, windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CopyConnection("one", options.Name, options.Drives[0], true)
	lock.Close()
	if err == nil || len(s.profiles) != count || len(methods) != calls+2 || methods[len(methods)-1] != "/config/delete" {
		t.Fatal("failed copy left published profile", methods, err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(data, after) {
		t.Fatal("failed copy changed source file")
	}
	for _, drive := range []string{source.Drive, "C:", `\\server\share`, "bad"} {
		if _, err := s.CopyConnection("one", "非法副本", drive, true); err == nil {
			t.Fatal("unavailable drive accepted", drive)
		}
	}
	if _, err := s.CopyConnection("one", strings.Repeat("字", 81), options.Drives[0], false); err == nil {
		t.Fatal("oversized name accepted")
	}
}

func TestConnectionManagementRefusesBusyAndStartup(t *testing.T) {
	s := favoriteTestService(t)
	for _, ids := range [][]string{nil, {}, {"missing"}, {"one", "one"}} {
		if _, err := s.MountConnections(ids); err == nil {
			t.Fatal("invalid mount selection accepted")
		}
		if _, err := s.UnmountConnections(ids); err == nil {
			t.Fatal("invalid unmount selection accepted")
		}
		if _, err := s.DeleteConnections(ids); err == nil {
			t.Fatal("invalid deletion selection accepted")
		}
	}
	_, finish, err := s.beginOperation("fixture")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetConnectionsAutoMount([]string{"one"}, true); err == nil {
		t.Fatal("busy operation accepted")
	}
	finish()
	s.startupActive = true
	if _, err := s.SetConnectionsAutoMount([]string{"one"}, true); err == nil {
		t.Fatal("startup metadata change accepted")
	}
	if _, err := s.DeleteConnections([]string{"one"}); err == nil {
		t.Fatal("startup deletion accepted")
	}
	if _, err := s.CopyConnection("one", "copy", "X:", false); err == nil {
		t.Fatal("startup copy accepted")
	}
}

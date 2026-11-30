package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConnectionGroupsLocalAtomicLifecycle(t *testing.T) {
	s := favoriteTestService(t)
	s.profiles = append(s.profiles, Profile{ID: "three", Name: "three", Drive: "X:"})
	baseline := append([]Profile{}, s.profiles...)
	if err := s.MoveConnectionsToGroup([]string{"one", "three"}, " 工作资料 "); err != nil {
		t.Fatal(err)
	}
	if s.profiles[0].Group != "工作资料" || s.profiles[1].Group != "" || s.profiles[2].Group != "工作资料" {
		t.Fatal(s.profiles)
	}
	if sameConnectionImportBase(baseline, s.profiles) {
		t.Fatal("group changes must invalidate an import preview")
	}
	if err := s.MoveConnectionInGroup("three", -1); err != nil {
		t.Fatal(err)
	}
	if s.profiles[0].ID != "three" || s.profiles[1].ID != "two" || s.profiles[2].ID != "one" {
		t.Fatal("other group moved", s.profiles)
	}
	if err := s.RenameConnectionGroup("工作资料", "私人资料"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("私人资料")) || bytes.Contains(data, []byte("synthetic-private")) {
		t.Fatal("unencrypted metadata")
	}
	plain, err := crypt(data, true)
	if err != nil {
		t.Fatal(err)
	}
	var restored []Profile
	if err = json.Unmarshal(plain, &restored); err != nil || !reflect.DeepEqual(restored, s.profiles) {
		t.Fatal("restart data mismatch", err)
	}
	for _, p := range s.profiles {
		for _, old := range baseline {
			if p.ID == old.ID {
				p.Group = ""
				if !reflect.DeepEqual(p, old) {
					t.Fatal("connection settings changed")
				}
			}
		}
	}
	if err = s.RenameConnectionGroup("私人资料", ""); err != nil {
		t.Fatal(err)
	}
	for _, p := range s.profiles {
		if p.Group != "" {
			t.Fatal("dissolve did not retain ungrouped connections")
		}
	}
}

func TestConnectionGroupsInvalidRequestsAndWriteRollback(t *testing.T) {
	s := favoriteTestService(t)
	if err := s.MoveConnectionsToGroup([]string{"one"}, "keep"); err != nil {
		t.Fatal(err)
	}
	before := append([]Profile{}, s.profiles...)
	disk, _ := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	for _, name := range []string{"未分组", "x\ny", strings.Repeat("中", 33), string([]byte{0xff})} {
		if err := s.MoveConnectionsToGroup([]string{"one"}, name); err == nil {
			t.Fatal("invalid group accepted", name)
		}
	}
	for _, ids := range [][]string{nil, {"one", "one"}, {"one", "missing"}, {""}} {
		if err := s.MoveConnectionsToGroup(ids, "x"); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	if err := s.MoveConnectionInGroup("one", 0); err == nil {
		t.Fatal("invalid direction")
	}
	if err := s.MoveConnectionInGroup("one", 1); err == nil {
		t.Fatal("cross-group reorder accepted")
	}
	if err := s.RenameConnectionGroup("missing", "new"); err == nil {
		t.Fatal("missing group accepted")
	}
	lock, _, err := migrationOpen(filepath.Join(s.dir, "profiles.enc"), windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	err = s.MoveConnectionsToGroup([]string{"one", "two"}, "must-fail")
	lock.Close()
	if err == nil {
		t.Fatal("locked save succeeded")
	}
	after, _ := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	if !bytes.Equal(disk, after) || !reflect.DeepEqual(before, s.profiles) {
		t.Fatal("failed operation mutated memory/disk")
	}
	_, finish, err := s.beginOperation("occupied")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RenameConnectionGroup("keep", "new"); err == nil {
		t.Fatal("overlap accepted")
	}
	finish()
}

func TestConnectionGroupLimitAndCollision(t *testing.T) {
	s := favoriteTestService(t)
	s.profiles = nil
	for i := 0; i < 64; i++ {
		s.profiles = append(s.profiles, Profile{ID: fmt.Sprint(i), Group: fmt.Sprint(i)})
	}
	s.profiles = append(s.profiles, Profile{ID: "new"})
	if err := s.MoveConnectionsToGroup([]string{"new"}, "overflow"); err == nil {
		t.Fatal("group limit exceeded")
	}
	if err := s.MoveConnectionsToGroup([]string{"new"}, "0"); err != nil {
		t.Fatal("existing group should fit", err)
	}
	if err := s.RenameConnectionGroup("0", "1"); err == nil {
		t.Fatal("implicit merge accepted")
	}
}

func TestConnectionGroupBatchScopeAndCancellation(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprint(cancel), func(t *testing.T) {
			s := &DesktopService{done: make(chan struct{}), safeDriveReuse: true, profiles: []Profile{{ID: "a", Drive: "Z:", Group: "A"}, {ID: "b", Drive: "Y:", Group: "B"}, {ID: "c", Drive: "X:", Group: "A"}, {ID: "d", Drive: "W:"}}}
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				paths = append(paths, r.URL.Path)
				if r.URL.Path == "/mount/listmounts" {
					fmt.Fprint(w, `{"mountPoints":[{"MountPoint":"Z:","Fs":"a:"},{"MountPoint":"Y:","Fs":"b:"},{"MountPoint":"X:","Fs":"c:"},{"MountPoint":"W:","Fs":"d:"}]}`)
					return
				}
				var in map[string]any
				json.NewDecoder(r.Body).Decode(&in)
				if in["mountPoint"] == "Y:" || in["mountPoint"] == "W:" {
					t.Error("other group touched")
				}
				if cancel {
					s.CancelOperation()
				}
				fmt.Fprint(w, `{}`)
			}))
			defer server.Close()
			s.addr = server.URL
			s.client = server.Client()
			report, err := s.UnmountGroup("A")
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Items) != 2 || report.Items[0].ID != "a" || report.Items[1].ID != "c" || report.Items[0].State != "success" {
				t.Fatal(report)
			}
			if cancel && (!report.Cancelled || report.Items[1].State != "cancelled") {
				t.Fatal("cancel semantics lost", report)
			}
			if !cancel && report.Items[1].State != "success" {
				t.Fatal(report)
			}
			before := len(paths)
			if _, err = s.UnmountGroup("missing"); err == nil || len(paths) != before {
				t.Fatal("missing group sent engine request")
			}
		})
	}
}

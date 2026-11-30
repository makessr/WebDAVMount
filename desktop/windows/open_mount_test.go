package desktop

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenMountedDriveRequiresOwnershipAndOpensOnlyRoot(t *testing.T) {
	payload := `{"mountPoints":[{"Fs":"owner:","MountPoint":"Z:"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(payload))
	}))
	defer server.Close()
	s := &DesktopService{addr: server.URL, client: server.Client(), done: make(chan struct{}), profiles: []Profile{{ID: "owner", Drive: "Z:"}, {ID: "other", Drive: "Z:"}}}
	opened := ""
	s.openDirectory = func(path string) error { opened = path; return nil }
	if err := s.OpenMountedDrive("owner"); err != nil || opened != "Z:\\" {
		t.Fatal(opened, err)
	}
	opened = ""
	if err := s.OpenMountedDrive("other"); err == nil || opened != "" {
		t.Fatal("other connection opened owner disk")
	}
	payload = `{"mountPoints":[{"MountPoint":"Z:"}]}`
	if err := s.OpenMountedDrive("owner"); err == nil || opened != "" {
		t.Fatal("unknown mount identity was accepted")
	}
	payload = `{"mountPoints":[{"Fs":"owner:","MountPoint":"Z:"}]}`
	s.openDirectory = func(string) error { return errors.New("private-path-or-secret") }
	if err := s.OpenMountedDrive("owner"); err == nil || strings.Contains(err.Error(), "private-path") {
		t.Fatal("shell failure was not sanitized", err)
	}
	close(s.done)
	if err := s.OpenMountedDrive("owner"); err == nil {
		t.Fatal("offline engine accepted")
	}
}

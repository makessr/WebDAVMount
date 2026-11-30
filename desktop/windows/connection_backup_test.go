package desktop

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"webdavmount/internal/connectionbackup"
)

func TestConnectionBackupRealEngineRoundTrip(t *testing.T) {
	engine, e := filepath.Abs("bin/rclone.exe")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(engine); e != nil {
		t.Skip("requires packaged engine")
	}
	fixture := t.TempDir()
	file := filepath.Join(fixture, "迁移测试.txt")
	original := []byte("只读迁移 fixture")
	if e = os.WriteFile(file, original, 0600); e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := ln.Addr().String()
	ln.Close()
	server := exec.Command(engine, "serve", "webdav", fixture, "--addr", address, "--user", "fixture", "--pass", "synthetic-dav-password")
	if e = server.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	for i := 0; i < 60; i++ {
		response, e := http.Get("http://" + address)
		if e == nil {
			response.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	source, e := newDesktop(t.TempDir(), engine)
	if e != nil {
		t.Fatal(e)
	}
	defer source.close()
	p, e := source.Save(Profile{Name: "换机验收", URL: "http://" + address, User: "fixture", Password: "synthetic-dav-password", Drive: "W:", AutoMount: true})
	if e != nil {
		t.Fatal(e)
	}
	backup := filepath.Join(t.TempDir(), "portable.wdmconnections")
	source.chooseConnectionExport = func() (string, error) { return backup, nil }
	if _, e = source.ExportConnectionBackup([]string{p.ID}, connectionTestPassword, true); e != nil {
		t.Fatal(e)
	}
	targetDirectory := t.TempDir()
	target, e := newDesktop(targetDirectory, engine)
	if e != nil {
		t.Fatal(e)
	}
	target.chooseConnectionImport = func() (string, error) { return backup, nil }
	preview, e := target.PreviewConnectionImport(connectionTestPassword)
	if e != nil {
		target.close()
		t.Fatal(e)
	}
	if count, e := target.ApplyConnectionImport(preview.Token, []int{0}); e != nil || count != 1 {
		target.close()
		t.Fatal(count, e)
	}
	imported := target.profiles[0]
	if imported.AutoMount || imported.ID == p.ID {
		target.close()
		t.Fatal("unsafe identity or automount")
	}
	listing, e := target.Browse(imported.ID, "")
	if e != nil || len(listing["list"].([]any)) != 1 {
		target.close()
		t.Fatal(listing, e)
	}
	target.close()
	restarted, e := newDesktop(targetDirectory, engine)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.close()
	if _, e = restarted.Browse(imported.ID, ""); e != nil {
		t.Fatal("restart lost credentials", e)
	}
	check, _ := os.ReadFile(file)
	if !bytes.Equal(check, original) {
		t.Fatal("remote fixture modified")
	}
}

const connectionTestPassword = "synthetic-backup-password-2026"

func backupFixture() connectionbackup.Archive {
	return connectionbackup.Archive{Version: 1, CreatedAt: time.Now().UTC().Format(time.RFC3339), IncludesPasswords: true, Connections: []connectionbackup.Connection{{Name: "测试盘", URL: "https://one.example.com/dav/", User: "fixture", Password: "synthetic-dav-password", Drive: "W:"}, {Name: "测试盘", URL: "https://two.example.com/dav/", User: "fixture", Password: "synthetic-dav-password-two", Drive: "W:"}}}
}
func writeFixtureBackup(t *testing.T, a connectionbackup.Archive) string {
	t.Helper()
	data, e := connectionbackup.Seal(a, connectionTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(t.TempDir(), "synthetic.wdmconnections")
	if e = os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	return p
}

type importEngineFixture struct {
	paths      []string
	configured map[string]bool
	failAt     int
	creates    int
	cancel     bool
}

func importService(t *testing.T) (*DesktopService, *importEngineFixture) {
	t.Helper()
	f := &importEngineFixture{configured: map[string]bool{}}
	s := &DesktopService{dir: t.TempDir(), done: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.paths = append(f.paths, r.URL.Path)
		var body struct {
			Name string `json:"name"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/config/create" {
			f.creates++
			f.configured[body.Name] = true
			if f.cancel {
				s.CancelOperation()
			}
			if f.failAt == f.creates {
				w.WriteHeader(500)
				w.Write([]byte(`{"error":"synthetic"}`))
				return
			}
		}
		if r.URL.Path == "/config/delete" {
			delete(f.configured, body.Name)
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	s.addr = server.URL
	s.client = server.Client()
	t.Cleanup(func() { s.DiscardConnectionImport(sessionToken(s)) })
	return s, f
}
func sessionToken(s *DesktopService) string {
	if s.connectionImport == nil {
		return ""
	}
	return s.connectionImport.preview.Token
}

func TestConnectionImportPlan(t *testing.T) {
	a := backupFixture()
	a.Connections = append(a.Connections, a.Connections[0])
	existing := []Profile{{Name: "测试盘", URL: "https://different.example.com/", Drive: "W:"}}
	rows := planConnectionImport(a, existing, 1<<('D'-'A'))
	if rows[0].Drive != "E:" || rows[1].Drive != "F:" || rows[0].Name == rows[1].Name || rows[0].Name == existing[0].Name || rows[2].Status != "duplicate" {
		t.Fatal(rows)
	}
	if planConnectionImport(a, existing, ^uint32(0))[0].Status != "unavailable" {
		t.Fatal("exhausted drives accepted")
	}
	existing[0].URL = "https://ONE.example.com/dav"
	existing[0].User = "fixture"
	if planConnectionImport(a, existing, 0)[0].Status != "duplicate" {
		t.Fatal("duplicate not skipped")
	}
}

func TestConnectionExportSelectedOptionalSecretsAndNoOverwrite(t *testing.T) {
	s, _ := importService(t)
	s.profiles = []Profile{{ID: "first", Name: "一", URL: "https://one.example.com/", User: "qa", Password: "synthetic-secret", Drive: "W:", AutoMount: true}, {ID: "second", Name: "二", URL: "https://two.example.com/", Drive: "X:"}}
	for _, include := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "backup.wdmconnections")
		s.chooseConnectionExport = func() (string, error) { return path, nil }
		result, e := s.ExportConnectionBackup([]string{"first"}, connectionTestPassword, include)
		if e != nil || result.Count != 1 {
			t.Fatal(result, e)
		}
		data, _ := os.ReadFile(path)
		a, e := connectionbackup.Open(data, connectionTestPassword)
		if e != nil || len(a.Connections) != 1 || a.IncludesPasswords != include {
			t.Fatal(a, e)
		}
		if (a.Connections[0].Password != "") != include {
			t.Fatal("password inclusion policy")
		}
		if bytes.Contains(data, []byte("synthetic-secret")) {
			t.Fatal("plaintext backup")
		}
		if _, e = s.ExportConnectionBackup([]string{"first"}, connectionTestPassword, include); e == nil {
			t.Fatal("overwrote existing backup")
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(data, after) {
			t.Fatal("existing backup modified")
		}
	}
	s.chooseConnectionExport = func() (string, error) { return "", nil }
	r, e := s.ExportConnectionBackup([]string{"first"}, connectionTestPassword, false)
	if e != nil || r.Path != "" {
		t.Fatal(r, e)
	}
	for _, path := range []string{`relative.wdmconnections`, `\\server\share\file.wdmconnections`, `C:\NUL.wdmconnections`, `C:\file.wdmconnections.`, `C:\file.wdmconnections:stream`, `C:\..\file.wdmconnections`} {
		if connectionBackupPath(path) == nil {
			t.Fatal(path)
		}
	}
}

func TestConnectionImportSelectiveEncryptedAtomicAndReplay(t *testing.T) {
	s, f := importService(t)
	a := backupFixture()
	path := writeFixtureBackup(t, a)
	s.chooseConnectionImport = func() (string, error) { return path, nil }
	p, e := s.PreviewConnectionImport(connectionTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	data, _ := json.Marshal(p)
	if bytes.Contains(data, []byte("synthetic-dav-password")) {
		t.Fatal("preview leaked secret")
	}
	s.DiscardConnectionImport("wrong-token")
	if s.connectionImport == nil {
		t.Fatal("wrong token discarded live preview")
	}
	count, e := s.ApplyConnectionImport(p.Token, []int{1})
	if e != nil || count != 1 {
		t.Fatal(count, e)
	}
	if len(s.profiles) != 1 || s.profiles[0].AutoMount || s.profiles[0].Password != a.Connections[1].Password || !strings.HasPrefix(s.profiles[0].ID, "dav") {
		t.Fatal("import state")
	}
	encrypted, e := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	if e != nil || bytes.Contains(encrypted, []byte(a.Connections[1].Password)) {
		t.Fatal("DPAPI persistence", e)
	}
	plain, e := crypt(encrypted, true)
	if e != nil {
		t.Fatal(e)
	}
	var restored []Profile
	if json.Unmarshal(plain, &restored) != nil || !reflect.DeepEqual(restored[0], s.profiles[0]) {
		t.Fatal("encrypted restore")
	}
	clear(plain)
	if _, e = s.ApplyConnectionImport(p.Token, []int{1}); e == nil {
		t.Fatal("replay accepted")
	}
	if len(f.paths) != 1 || f.paths[0] != "/config/create" {
		t.Fatal("unexpected mount or remote call", f.paths)
	}
}

func TestConnectionImportFailurePreservesOriginal(t *testing.T) {
	for _, failure := range []string{"configure", "persist", "cancel", "stale", "expired", "selection", "password"} {
		t.Run(failure, func(t *testing.T) {
			s, f := importService(t)
			s.profiles = []Profile{{ID: "original", Name: "原连接", URL: "https://original.example.com/", Password: "original-synthetic-secret", Drive: "V:", AutoMount: true}}
			if e := s.persist(s.profiles); e != nil {
				t.Fatal(e)
			}
			originalPath := filepath.Join(s.dir, "profiles.enc")
			before, _ := os.ReadFile(originalPath)
			path := writeFixtureBackup(t, backupFixture())
			s.chooseConnectionImport = func() (string, error) { return path, nil }
			password := connectionTestPassword
			if failure == "password" {
				password = "different-test-password"
			}
			p, e := s.PreviewConnectionImport(password)
			if failure == "password" {
				if e == nil {
					t.Fatal("wrong password accepted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			switch failure {
			case "configure":
				f.failAt = 2
			case "persist":
				s.dir = filepath.Join(s.dir, "missing")
			case "cancel":
				f.cancel = true
			case "stale":
				s.profiles[0].Name = "已修改"
			case "expired":
				s.connectionImport.preview.ExpiresAt = time.Now().Add(-time.Minute).Format(time.RFC3339)
			}
			indices := []int{0, 1}
			if failure == "selection" {
				indices = []int{0, 0}
			}
			if _, e = s.ApplyConnectionImport(p.Token, indices); e == nil {
				t.Fatal("failure reported success")
			}
			after, _ := os.ReadFile(originalPath)
			if !bytes.Equal(before, after) || len(s.profiles) != 1 || len(f.configured) != 0 {
				t.Fatal("failure mutated state", failure, len(f.configured))
			}
		})
	}
}

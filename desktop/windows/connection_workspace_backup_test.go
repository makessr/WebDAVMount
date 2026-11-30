package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"webdavmount/internal/connectionbackup"
	"webdavmount/internal/providers"
)

func TestConnectionNotesRemainLocalAndRoundTripInWorkspace(t *testing.T) {
	service, engine := importService(t)
	service.profiles = []Profile{
		{ID: "dav1", Name: "资料", URL: "https://note.example.com/", Drive: "W:"},
		{ID: "dav2", Name: "存储", Provider: "aws", URL: "https://s3.amazonaws.com/test-bucket", User: "fixture", Drive: "X:", Storage: &providers.ObjectOptions{Region: "us-east-1"}},
	}
	const note = "中文归档 🗂"
	if err := service.SaveConnectionNote("dav1", "  "+note+"  "); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"第一行\n第二行", strings.Repeat("文", 121)} {
		if err := service.SaveConnectionNote("dav1", invalid); err == nil {
			t.Fatal("invalid note was accepted")
		}
	}
	local, err := os.ReadFile(filepath.Join(service.dir, "profiles.enc"))
	if err != nil || bytes.Contains(local, []byte(note)) || len(engine.paths) != 0 {
		t.Fatal("note edit did not remain local and encrypted", err)
	}
	plain, err := crypt(local, true)
	if err != nil || !bytes.Contains(plain, []byte(note)) {
		t.Fatal("note was not persisted", err)
	}
	file := filepath.Join(t.TempDir(), "notes.wdmconnections")
	service.chooseConnectionExport = func() (string, error) { return file, nil }
	if _, err := service.ExportWorkspaceBackup([]string{"dav1", "dav2"}, connectionTestPassword, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || bytes.Contains(data, []byte(note)) {
		t.Fatal("backup note was not encrypted", err)
	}
	archive, err := connectionbackup.Open(data, connectionTestPassword)
	if err != nil || archive.Version != 5 || archive.Connections[0].Note != note || archive.Connections[1].Storage == nil {
		t.Fatal("workspace omitted note or storage metadata", err)
	}
	archive.Version = 4
	if _, err := connectionbackup.Seal(archive, connectionTestPassword); err == nil {
		t.Fatal("version 4 accepted a note")
	}
	target, _ := importService(t)
	target.chooseConnectionImport = func() (string, error) { return file, nil }
	preview, err := target.PreviewConnectionImport(connectionTestPassword)
	if err != nil || !preview.Rows[0].HasNote || preview.Rows[1].HasNote {
		t.Fatal("preview did not flag the note correctly", err)
	}
	if n, err := target.ApplyConnectionImport(preview.Token, []int{0}); err != nil || n != 1 || target.profiles[0].Note != note {
		t.Fatal("import did not restore the note", err)
	}
	if err := service.SaveConnectionNote("dav1", ""); err != nil || service.profiles[0].Note != "" {
		t.Fatal("clearing the note failed", err)
	}
}

func TestWorkspaceBackupRestoresOrderGroupsFavoritesAndNewIdentities(t *testing.T) {
	s, _ := importService(t)
	s.profiles = []Profile{
		{ID: "old-b", Name: "资料", URL: "https://two.example.com/", Drive: "X:", Group: "工作", DirectoryFavorites: []DirectoryFavorite{{ID: "old-root", Name: "根目录", Path: ""}, {ID: "old-doc", Name: "文档", Path: "中文/资料"}}},
		{ID: "old-a", Name: "文档", URL: "https://one.example.com/", Drive: "W:", Group: "工作"},
	}
	file := filepath.Join(t.TempDir(), "workspace.wdmconnections")
	s.chooseConnectionExport = func() (string, error) { return file, nil }
	if _, e := s.ExportWorkspaceBackup([]string{"old-a", "old-b"}, connectionTestPassword, false); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	archive, e := connectionbackup.Open(data, connectionTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	if archive.Version != 2 || archive.Connections[0].Name != "资料" || archive.Connections[0].Group != "工作" || len(archive.Connections[0].Favorites) != 2 {
		t.Fatal(archive)
	}
	target, _ := importService(t)
	target.profiles = []Profile{{ID: "existing", Name: "原网盘", URL: "https://existing.example.com/", Drive: "Z:", Group: "工作"}}
	before := append([]Profile(nil), target.profiles...)
	target.chooseConnectionImport = func() (string, error) { return file, nil }
	preview, e := target.PreviewConnectionImport(connectionTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	if preview.Rows[0].FavoriteCount != 2 || preview.Rows[0].Group != "工作" {
		t.Fatal(preview)
	}
	if n, e := target.ApplyConnectionImport(preview.Token, []int{1, 0}); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	if !reflect.DeepEqual(target.profiles[0], before[0]) || target.profiles[1].Name != "资料" || target.profiles[2].Name != "文档" {
		t.Fatal(target.profiles)
	}
	p := target.profiles[1]
	if p.Group != "工作" || p.AutoMount || p.ID == "old-b" || len(p.DirectoryFavorites) != 2 || p.DirectoryFavorites[0].ID == "old-root" || p.DirectoryFavorites[1].Path != "中文/资料" {
		t.Fatal(p)
	}
	encrypted, e := os.ReadFile(filepath.Join(target.dir, "profiles.enc"))
	if e != nil {
		t.Fatal(e)
	}
	plain, e := crypt(encrypted, true)
	if e != nil {
		t.Fatal(e)
	}
	var saved []Profile
	if e = json.Unmarshal(plain, &saved); e != nil || !reflect.DeepEqual(saved, target.profiles) {
		t.Fatal(saved, e)
	}
}

func TestWorkspaceImportGroupLimitRejectsBeforeEngineChanges(t *testing.T) {
	s, engine := importService(t)
	for i := 0; i < 64; i++ {
		s.profiles = append(s.profiles, Profile{ID: fmt.Sprint(i), Name: fmt.Sprint(i), URL: fmt.Sprintf("https://existing-%d.example.com/", i), Drive: "W:", Group: fmt.Sprint(i)})
	}
	a := backupFixture()
	a.Version = 2
	a.Connections = a.Connections[:1]
	a.Connections[0].Group = "新增分组"
	file := writeFixtureBackup(t, a)
	s.chooseConnectionImport = func() (string, error) { return file, nil }
	preview, e := s.PreviewConnectionImport(connectionTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ApplyConnectionImport(preview.Token, []int{0}); e == nil {
		t.Fatal("group limit accepted")
	}
	if engine.creates != 0 || len(s.profiles) != 64 {
		t.Fatal("partial import before group validation")
	}
}

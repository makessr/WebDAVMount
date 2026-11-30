package desktop

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"webdavmount/internal/connectionbackup"

	"golang.org/x/sys/windows"
)

func favoriteTestService(t *testing.T) *DesktopService {
	t.Helper()
	return &DesktopService{dir: t.TempDir(), profiles: []Profile{{ID: "one", Name: "one", URL: "https://example.test/dav", Drive: "Z:", Password: "synthetic-private"}, {ID: "two", Name: "two", URL: "https://second.test/dav", Drive: "Y:"}}, client: &http.Client{Transport: desktopUpdateTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("favorites operation sent a network request")
		return nil, nil
	})}}
}
func TestDirectoryFavoritesLifecycleIsolationAndEncryptedPersistence(t *testing.T) {
	s := favoriteTestService(t)
	a, err := s.SaveDirectoryFavorite("one", DirectoryFavorite{Name: " 中文资料 ", Path: "工作 # %/备份"})
	if err != nil || len(a) != 1 || a[0].Name != "中文资料" {
		t.Fatal(a, err)
	}
	b, err := s.SaveDirectoryFavorite("one", DirectoryFavorite{Name: "根目录", Path: ""})
	if err != nil || len(b) != 2 {
		t.Fatal(b, err)
	}
	if _, err = s.SaveDirectoryFavorite("one", DirectoryFavorite{Name: "重复", Path: ""}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err = s.SaveDirectoryFavorite("one", DirectoryFavorite{ID: a[0].ID, Name: "改名", Path: "elsewhere"}); err == nil {
		t.Fatal("rename changed remote path")
	}
	a[0].Name = "mutate caller"
	items, _ := s.DirectoryFavorites("one")
	if items[0].Name != "中文资料" {
		t.Fatal("snapshot alias")
	}
	items[0].Name = "工作资料"
	items, err = s.SaveDirectoryFavorite("one", items[0])
	if err != nil {
		t.Fatal(err)
	}
	items, err = s.MoveDirectoryFavorite("one", items[1].ID, -1)
	if err != nil || items[0].Path != "" {
		t.Fatal(items, err)
	}
	other, _ := s.DirectoryFavorites("two")
	if len(other) != 0 {
		t.Fatal("favorites leaked across connections")
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"工作资料", "工作 # %/备份", "synthetic-private"} {
		if bytes.Contains(data, []byte(value)) {
			t.Fatal("plaintext persisted")
		}
	}
	plain, err := crypt(data, true)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	var restored []Profile
	if json.Unmarshal(plain, &restored) != nil || !reflect.DeepEqual(restored, s.profiles) {
		t.Fatal("profile preferences not restored")
	}
	items, err = s.RemoveDirectoryFavorite("one", items[0].ID)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
}
func TestDirectoryFavoritesLimitsAndRollback(t *testing.T) {
	s := favoriteTestService(t)
	for _, item := range []DirectoryFavorite{{Name: "", Path: "ok"}, {Name: strings.Repeat("字", 81), Path: "ok"}, {Name: "bad\nname", Path: "ok"}, {Name: "name", Path: "../escape"}, {Name: "name", Path: "/root"}, {Name: "name", Path: `a\b`}} {
		if _, err := s.SaveDirectoryFavorite("one", item); err == nil {
			t.Fatal("invalid favorite accepted", item)
		}
	}
	for i := 0; i < 100; i++ {
		s.profiles[0].DirectoryFavorites = append(s.profiles[0].DirectoryFavorites, DirectoryFavorite{ID: strings.Repeat("x", i+1), Name: "name", Path: strings.Repeat("p", i+1)})
	}
	// IDs are bounded independently; use valid unique fixed-width identifiers.
	for i := range s.profiles[0].DirectoryFavorites {
		s.profiles[0].DirectoryFavorites[i].ID = string(rune('a' + i))
	}
	if _, err := s.SaveDirectoryFavorite("one", DirectoryFavorite{Name: "overflow", Path: "new"}); err == nil {
		t.Fatal("limit exceeded")
	}
	s.profiles[0].DirectoryFavorites = nil
	items, err := s.SaveDirectoryFavorite("one", DirectoryFavorite{Name: "keep", Path: "keep"})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	baseline := append([]DirectoryFavorite{}, items...)
	lock, _, err := migrationOpen(filepath.Join(s.dir, "profiles.enc"), windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SaveDirectoryFavorite("one", DirectoryFavorite{Name: "must fail", Path: "new"})
	lock.Close()
	if err == nil {
		t.Fatal("locked save succeeded")
	}
	after, _ := os.ReadFile(filepath.Join(s.dir, "profiles.enc"))
	current, _ := s.DirectoryFavorites("one")
	if !bytes.Equal(before, after) || !reflect.DeepEqual(current, baseline) {
		t.Fatal("failed save changed memory or disk")
	}
	_, finish, err := s.beginOperation("occupied")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if _, err = s.RemoveDirectoryFavorite("one", items[0].ID); err == nil {
		t.Fatal("overlapped another operation")
	}
}
func TestDirectoryFavoritesBackupBoundaryAndImportPreviewChange(t *testing.T) {
	if !sameConnectionImportBase(nil, []Profile{}) || !sameConnectionImportBase([]Profile{{ID: "a"}}, []Profile{{ID: "a", DirectoryFavorites: []DirectoryFavorite{}}}) {
		t.Fatal("nil and empty logical lists changed preview identity")
	}
	s := favoriteTestService(t)
	const password = "synthetic-backup-password"
	if err := s.MoveConnectionsToGroup([]string{"one"}, "SYNTHETIC-GROUP-PRIVACY"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDirectoryFavorite("one", DirectoryFavorite{Name: "private favorite", Path: "SYNTHETIC-FOLDER-PRIVACY"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "connections.wdmconnections")
	s.chooseConnectionExport = func() (string, error) { return file, nil }
	if _, err := s.ExportConnectionBackup([]string{"one"}, password, false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file)
	archive, err := connectionbackup.Open(data, password)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := json.Marshal(archive)
	if bytes.Contains(plain, []byte("SYNTHETIC-FOLDER-PRIVACY")) {
		t.Fatal("local favorites silently exported")
	}
	if bytes.Contains(plain, []byte("SYNTHETIC-GROUP-PRIVACY")) {
		t.Fatal("local groups silently exported")
	}
	archive.Connections[0].URL = "https://new-import.test/dav"
	archive.Connections[0].Name = "new import"
	archive.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	data, err = connectionbackup.Seal(archive, password)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	s.chooseConnectionImport = func() (string, error) { return file, nil }
	preview, err := s.PreviewConnectionImport(password)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DiscardConnectionImport(preview.Token)
	items, _ := s.DirectoryFavorites("one")
	items[0].Name = "changed while preview open"
	if _, err = s.SaveDirectoryFavorite("one", items[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyConnectionImport(preview.Token, []int{0}); err == nil {
		t.Fatal("stale import baseline accepted")
	}
}

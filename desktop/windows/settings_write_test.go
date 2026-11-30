package desktop

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSettingsFailedReplacementPreservesAndCleans(t *testing.T) {
	for _, kind := range []string{"profiles", "cache"} {
		t.Run(kind, func(t *testing.T) {
			s := &DesktopService{dir: t.TempDir()}
			name := "profiles.enc"
			write := func() error { return s.persist([]Profile{{ID: "fixture", Name: "保存验证"}}) }
			if kind == "cache" {
				name = "cache-settings.json"
				write = func() error { return s.writeCacheSettings(CacheSettings{MaxGiB: 3}) }
			}
			path := filepath.Join(s.dir, name)
			original := []byte("synthetic original bytes")
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			lock, _, err := migrationOpen(path, windows.GENERIC_READ, windows.OPEN_EXISTING, false)
			if err != nil {
				t.Fatal(err)
			}
			err = write()
			lock.Close()
			if err == nil {
				t.Fatal("locked destination accepted")
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatal("old settings changed", err)
			}
			entries, err := os.ReadDir(s.dir)
			if err != nil || len(entries) != 1 {
				t.Errorf("failed save left temporary files: %v, %v", entries, err)
			}
			if err := write(); err != nil {
				t.Fatal("retry after unlocking failed", err)
			}
			got, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "profiles" {
				got, err = crypt(got, true)
				if err != nil {
					t.Fatal(err)
				}
			}
			if !json.Valid(got) {
				t.Fatal("retry did not publish valid settings")
			}
		})
	}
}

func TestCorruptSettingsStopBeforeEngineAndPreserveBytes(t *testing.T) {
	for _, kind := range []string{"profiles", "cache"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			name, fragment := "profiles.enc", "无法解密连接配置"
			if kind == "cache" {
				name, fragment = "cache-settings.json", "缓存设置损坏"
			}
			path := filepath.Join(dir, name)
			original := []byte("invalid synthetic configuration")
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			// A nonexistent engine also proves the configuration error wins over
			// engine startup; no process is needed to run this refusal check.
			s, err := newDesktop(dir, filepath.Join(dir, "missing-engine.exe"))
			if s != nil {
				s.close()
				t.Fatal("corrupt state accepted")
			}
			if err == nil || !strings.Contains(err.Error(), fragment) {
				t.Fatal("wrong startup refusal", err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatal("corrupt original overwritten", err)
			}
		})
	}
}

func TestSettingsIgnoreLegacyTemporaryArtifacts(t *testing.T) {
	s := &DesktopService{dir: t.TempDir()}
	// A prior interrupted/failed save artifact is not an owned staging file of
	// this attempt. Do not reuse, overwrite, or delete it to publish new settings.
	for _, name := range []string{"profiles.enc.tmp", "cache-settings.json.tmp"} {
		if err := os.Mkdir(filepath.Join(s.dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.persist([]Profile{{Name: "临时文件隔离"}}); err != nil {
		t.Error(err)
	}
	if err := s.writeCacheSettings(CacheSettings{MaxGiB: 2}); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"profiles.enc.tmp", "cache-settings.json.tmp"} {
		info, err := os.Stat(filepath.Join(s.dir, name))
		if err != nil || !info.IsDir() {
			t.Fatal("legacy artifact changed", err)
		}
	}
}

func TestPublicSettingsFailureKeepsActiveState(t *testing.T) {
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(engine); err != nil {
		t.Skip("needs rclone")
	}
	s, err := newDesktop(t.TempDir(), engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	p, err := s.Save(Profile{Name: "原连接", URL: "http://127.0.0.1:1", Drive: "Z:"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dir, "profiles.enc")
	lock, _, err := migrationOpen(path, windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "未保存的修改"
	_, saveErr := s.Save(p)
	deleteErr := s.Delete(p.ID)
	lock.Close()
	if saveErr == nil || deleteErr == nil {
		t.Fatal("locked profile mutation succeeded")
	}
	if len(s.profiles) != 1 || s.profiles[0].ID != p.ID || s.profiles[0].Name != "原连接" {
		t.Fatal("failed save/delete changed active profile")
	}
	old := s.cacheSettings
	if err := s.writeCacheSettings(old); err != nil {
		t.Fatal(err)
	}
	lock, _, err = migrationOpen(filepath.Join(s.dir, "cache-settings.json"), windows.GENERIC_READ, windows.OPEN_EXISTING, false)
	if err != nil {
		t.Fatal(err)
	}
	pid := s.cmd.Process.Pid
	err = s.SaveCacheSettings(CacheSettings{MaxGiB: old.MaxGiB + 1})
	lock.Close()
	if err == nil || s.cacheSettings != old || s.cmd.Process.Pid != pid || !s.engineOnline() {
		t.Fatal("failed cache save changed active engine/settings", err)
	}
	if _, err := s.Save(p); err != nil {
		t.Fatal("public profile retry failed", err)
	}
	if err := s.SaveCacheSettings(CacheSettings{MaxGiB: old.MaxGiB + 1}); err != nil {
		t.Fatal("public cache retry failed", err)
	}
}

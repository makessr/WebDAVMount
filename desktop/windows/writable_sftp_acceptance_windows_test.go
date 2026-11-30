//go:build windows

package desktop

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestProtectedSFTPMountWinFsp(t *testing.T) {
	engine, port := os.Getenv("WEBDAVMOUNT_SFTP_ENGINE"), os.Getenv("WEBDAVMOUNT_SFTP_TEST_PORT")
	if engine == "" || port == "" {
		t.Skip("requires the dedicated WinFsp engine and an isolated OpenSSH endpoint")
	}
	container, hostKey := os.Getenv("WEBDAVMOUNT_SFTP_TEST_CONTAINER"), os.Getenv("WEBDAVMOUNT_SFTP_TEST_HOST_KEY")
	if container == "" || hostKey == "" {
		t.Fatal("missing isolated fixture identity")
	}
	docker := func(args ...string) ([]byte, error) {
		t.Helper()
		return exec.Command("docker", append([]string{"exec", container}, args...)...).Output()
	}
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) == 0 {
		t.Fatal("requires a free drive letter", err)
	}
	drive := drives[0]
	local := func(path string) string { return filepath.Join(drive+"\\", path) }
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	const profile = "wdmsftpcandidate-winfsp"
	conf := filepath.Join(dir, "test.conf")
	password := os.Getenv("WEBDAVMOUNT_SFTP_TEST_PASSWORD")
	if password == "" {
		t.Fatal("missing isolated fixture password")
	}
	obscure := exec.Command(engine, "obscure", "-")
	obscure.Stdin = strings.NewReader(password + "\n")
	obscured, err := obscure.Output()
	if err != nil {
		t.Fatal(err)
	}
	data := "[" + profile + "]\ntype = sftp\nhost = 127.0.0.1\nport = " + port +
		"\nuser = mountfixture\nhost_keys = " + hostKey + "\npass = " + strings.TrimSpace(string(obscured)) +
		"\ndisable_hashcheck = true\nshell_type = none\nset_modtime = false\n"
	if err := os.WriteFile(conf, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	start := func(delay, logName string) func() {
		t.Helper()
		log := filepath.Join(dir, logName)
		cmd := exec.Command(engine, "mount", profile+":/publication-probe", drive, "--config", conf,
			"--cache-dir", cache, "--vfs-cache-mode", "full", "--vfs-write-back", delay, "--dir-cache-time", "1s",
			"--attr-timeout", "1s", "--no-modtime", "--log-level", "DEBUG", "--log-file", log)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		stopped := false
		stop := func() {
			if stopped {
				return
			}
			stopped = true
			_ = cmd.Process.Kill()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("candidate mount did not stop")
			}
			waitWritableCondition(t, "SFTP drive to disappear", func() bool {
				_, err := os.Stat(drive + "\\")
				return err != nil
			})
		}
		t.Cleanup(func() {
			stop()
			if t.Failed() {
				if content, err := os.ReadFile(log); err == nil {
					t.Log(string(content))
				}
			}
		})
		waitWritableCondition(t, "SFTP drive to appear", func() bool {
			select {
			case <-done:
				t.Fatal("SFTP candidate exited before the drive appeared")
			default:
			}
			_, err := os.Stat(local("existing.txt"))
			return err == nil
		})
		return stop
	}
	stop := start("45s", "before-restart.log")
	if got, err := os.ReadFile(local("existing.txt")); err != nil || string(got) != "original contents" {
		t.Fatalf("failed to read existing file: %q %v", got, err)
	}
	if f, err := os.OpenFile(local("existing.txt"), os.O_WRONLY|os.O_TRUNC, 0600); err == nil {
		_ = f.Close()
		t.Fatal("create-only mount opened an existing file for truncation")
	}
	_ = os.Remove(local("existing.txt"))
	_ = os.Rename(local("existing.txt"), local("renamed.txt"))
	if err := os.Mkdir(local("new-directory"), 0700); err == nil {
		t.Fatal("create-only candidate created a directory")
	}
	if got, err := docker("cat", "/publication-probe/existing.txt"); err != nil || string(got) != "original contents" {
		t.Fatal("existing remote file changed")
	}
	const beforeRestart = "pending data before exit"
	if err := os.WriteFile(local("after-restart.txt"), []byte(beforeRestart), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := docker("test", "!", "-e", "/publication-probe/after-restart.txt"); err != nil {
		t.Fatal("remote file appeared before writeback")
	}
	stop()
	stop = start("3s", "after-restart.log")
	defer stop()
	waitWritableCondition(t, "restored SFTP writeback", func() bool {
		got, err := docker("cat", "/publication-probe/after-restart.txt")
		return err == nil && string(got) == beforeRestart
	})
	// Recreate the on-disk state of an interruption after staging and
	// before publication. The next WinFsp process should reuse the stage.
	var metadataPath string
	var metadata map[string]any
	waitWritableCondition(t, "clean SFTP cache metadata", func() bool {
		_ = filepath.WalkDir(filepath.Join(cache, "vfsMeta"), func(name string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && entry.Name() == "after-restart.txt" {
				data, err := os.ReadFile(name)
				if err == nil && json.Unmarshal(data, &metadata) == nil && metadata["Dirty"] == false {
					metadataPath = name
				}
			}
			return nil
		})
		return metadataPath != ""
	})
	journalPaths, err := filepath.Glob(filepath.Join(cache, ".mountbridge-sftp-create", "*.json"))
	if err != nil || len(journalPaths) != 1 {
		t.Fatalf("did not find exactly one completed fixture journal: %v", err)
	}
	journalBytes, err := os.ReadFile(journalPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	var journal struct {
		Stage, Destination string
	}
	if err := json.Unmarshal(journalBytes, &journal); err != nil || journal.Destination != "/publication-probe/after-restart.txt" || !strings.HasPrefix(journal.Stage, "/publication-probe/.mountbridge-create-") {
		t.Fatal("the SFTP publication journal did not identify the generated fixture")
	}
	stop()
	if _, err := docker("rm", "--", journal.Destination); err != nil {
		t.Fatal("could not recreate the fixture state before publication", err)
	}
	metadata["Dirty"], metadata["WriteNew"] = true, true
	encoded, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metadataPath, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	stop = start("3s", "after-staged-restart.log")
	defer stop()
	waitWritableCondition(t, "reuse of journaled SFTP stage", func() bool {
		got, err := docker("stat", "-c", "%i", journal.Stage, journal.Destination)
		inodes := strings.Fields(string(got))
		return err == nil && len(inodes) == 2 && inodes[0] == inodes[1]
	})
	if after, err := os.ReadFile(journalPaths[0]); err != nil || !bytes.Equal(after, journalBytes) {
		t.Fatal("resumed publish replaced its existing journal")
	}
	entries, err := os.ReadDir(drive + "\\")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".mountbridge-create-") {
			t.Fatal("internal remote staging is visible through the mount")
		}
	}
	if err := os.WriteFile(local("collision.txt"), []byte("local competing content"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := docker("sh", "-c", "printf 'remote competitor' > /publication-probe/collision.txt"); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "blocked SFTP conflict", func() bool {
		body, err := os.ReadFile(filepath.Join(dir, "after-staged-restart.log"))
		return err == nil && bytes.Contains(body, []byte("protected SFTP creation is unconfirmed"))
	})
	if got, err := docker("cat", "/publication-probe/collision.txt"); err != nil || string(got) != "remote competitor" {
		t.Fatal("writeback replaced the competing destination")
	}
	retained := false
	_ = filepath.WalkDir(filepath.Join(cache, "vfs"), func(path string, item fs.DirEntry, err error) error {
		if err == nil && !item.IsDir() && item.Name() == "collision.txt" {
			got, err := os.ReadFile(path)
			retained = err == nil && string(got) == "local competing content"
		}
		return nil
	})
	if !retained {
		t.Fatal("failed SFTP publication discarded local pending content")
	}
	t.Log("real WinFsp and OpenSSH mount protected existing data, resumed cached creation, reused a durable stage and preserved a losing edit")
}

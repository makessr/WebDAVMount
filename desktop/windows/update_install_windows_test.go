package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateDownloadAutomaticallyLaunchesThenExits(t *testing.T) {
	s, _, _, body, _ := desktopUpdateFixture(t)
	s.dir = t.TempDir()
	path := filepath.Join(t.TempDir(), "setup.exe")
	s.chooseUpdateFile = func() (string, error) { return path, nil }
	if _, err := s.CheckForUpdates(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{}, 1)
	s.exit = func() { exited <- struct{}{} }
	launches := 0
	s.startUpdateInstaller = func(actual string) error {
		launches++
		if actual != path {
			t.Fatal(actual)
		}
		if err := os.WriteFile(actual, []byte("tamper"), 0600); err == nil {
			t.Fatal("installer not pinned against writes during launch")
		}
		return nil
	}
	state, err := s.DownloadUpdate()
	if err != nil || state.State != "installing" || launches != 1 {
		t.Fatal(state, err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("client exit not requested")
	}
	if _, _, err = s.beginOperation("new-transfer"); err == nil {
		t.Fatal("new work accepted after installer handoff")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(body) {
		t.Fatal("download not preserved", err)
	}
}

func TestUpdateInstallerStartFailureRetainsDownloadAndCanRetry(t *testing.T) {
	s, _, _, _, _ := desktopUpdateFixture(t)
	s.dir = t.TempDir()
	path := filepath.Join(t.TempDir(), "setup.exe")
	s.chooseUpdateFile = func() (string, error) { return path, nil }
	s.exit = func() { t.Error("exit on launch failure") }
	s.startUpdateInstaller = func(string) error { return errors.New("private native error") }
	if _, err := s.CheckForUpdates(); err != nil {
		t.Fatal(err)
	}
	state, err := s.DownloadUpdate()
	if err == nil || state.State != "downloaded" || state.DownloadedPath != path || s.closing {
		t.Fatal(state, err)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal("download lost", err)
	}
	exited := make(chan struct{}, 1)
	s.exit = func() { exited <- struct{}{} }
	s.startUpdateInstaller = func(string) error { return nil }
	state, err = s.InstallDownloadedUpdate()
	if err != nil || state.State != "installing" {
		t.Fatal(state, err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("retry did not exit")
	}
}

func TestUpdateInstallRetryRejectsModifiedExpiredAndUntrustedFiles(t *testing.T) {
	for _, kind := range []string{"changed", "expired", "signature", "missing", "link"} {
		t.Run(kind, func(t *testing.T) {
			s, m, _, body, _ := desktopUpdateFixture(t)
			s.dir = t.TempDir()
			path := filepath.Join(t.TempDir(), "setup.exe")
			s.chooseUpdateFile = func() (string, error) { return path, nil }
			s.exit = func() { t.Error("rejected installer exited client") }
			s.startUpdateInstaller = func(string) error { return errors.New("simulated first failure") }
			if _, err := s.CheckForUpdates(); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DownloadUpdate(); err == nil {
				t.Fatal("fixture launch unexpectedly succeeded")
			}
			s.startUpdateInstaller = func(string) error { t.Error("untrusted installer launched"); return nil }
			switch kind {
			case "changed":
				os.WriteFile(path, make([]byte, len(body)), 0600)
			case "expired":
				s.updateNow = func() time.Time { return time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC) }
			case "signature":
				s.updateEnvelope[len(s.updateEnvelope)/2] ^= 1
			case "missing":
				os.Remove(path)
			case "link":
				if err := os.Link(path, path+".link"); err != nil {
					t.Fatal(err)
				}
			}
			_ = m
			if _, err := s.InstallDownloadedUpdate(); err == nil || s.closing {
				t.Fatal("unsafe installation accepted", err)
			}
		})
	}
}

func TestUpdateInstallerWaitsForWritableUnmount(t *testing.T) {
	s, _, _, body, _ := desktopUpdateFixture(t)
	s.dir = t.TempDir()
	path := filepath.Join(t.TempDir(), "setup.exe")
	s.chooseUpdateFile = func() (string, error) { return path, nil }
	s.exit = func() { t.Error("update exited during a writable session") }
	s.startUpdateInstaller = func(string) error {
		t.Error("installer launched during a writable session")
		return nil
	}
	s.writable.Store(&writableSession{ID: "writable-fixture"})
	if _, err := s.CheckForUpdates(); err != nil {
		t.Fatal(err)
	}
	state, err := s.DownloadUpdate()
	if err == nil || state.State != "downloaded" || state.DownloadedPath != path || s.closing {
		t.Fatal(state, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(body) {
		t.Fatal("verified installer was not retained", err)
	}
}

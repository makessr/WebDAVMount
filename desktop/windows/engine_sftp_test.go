package desktop

import (
	"testing"

	"webdavmount/internal/providers"
)

func TestSFTPWritableProfileRequiresPinnedKey(t *testing.T) {
	base := Profile{ID: "sftp1", Provider: providers.SFTP, User: "backup", Password: "secret", HostKey: "ssh-ed25519 AAAAC3Nza"}
	cases := []struct {
		name    string
		profile Profile
		want    bool
	}{
		{"pinned key and password", base, true},
		{"missing host key", Profile{ID: "sftp1", Provider: providers.SFTP, User: "backup", Password: "secret"}, false},
		{"missing password", Profile{ID: "sftp1", Provider: providers.SFTP, User: "backup", HostKey: base.HostKey}, false},
		{"other provider", Profile{ID: "webdav1", Provider: providers.WebDAV, HostKey: base.HostKey, Password: "secret"}, false},
	}
	for _, c := range cases {
		if got := sftpCandidateProfile(c.profile); got != c.want {
			t.Errorf("%s: sftpCandidateProfile() = %v, want %v", c.name, got, c.want)
		}
	}
	if !writableMountProfileSupported(base) {
		t.Error("an SFTP profile with a pinned key should offer a writable mount")
	}
	if writableMountProfileSupported(Profile{ID: "sftp2", Provider: providers.SFTP, User: "backup", Password: "secret"}) {
		t.Error("an SFTP profile without a pinned key must stay read-only")
	}
}

func TestSFTPCreateEngineLabels(t *testing.T) {
	cases := map[string]bool{
		"v1.76.0-webdavmount-sftp-create-candidate":                                             true,
		"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection4-sftp1":          true,
		"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection4-replace1-sftp1": true,
		"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection4-replace1":       false,
		"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection3":                false,
		"": false,
	}
	for label, want := range cases {
		if got := engineSupportsSFTPCreate(map[string]any{"version": label}); got != want {
			t.Errorf("engineSupportsSFTPCreate(%q) = %v, want %v", label, got, want)
		}
	}
}

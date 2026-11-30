package desktop

import (
	"context"
	"strings"
	"testing"
)

func TestDriveReuseRequiresExactEngineRevision(t *testing.T) {
	for _, v := range []any{nil, "v1.76.0", "v1.76.0-webdavmount-nosmb", "v1.76.0-webdavmount-nosmb-remount-probe", "v1.76.0-webdavmount-nosmb-remount1-other", "v1.77.0-webdavmount-nosmb-remount1", 42} {
		if engineSupportsDriveReuse(map[string]any{"version": v}) {
			t.Fatalf("untested engine accepted: %v", v)
		}
	}
	if !engineSupportsDriveReuse(map[string]any{"version": "v1.76.0-webdavmount-nosmb-remount1"}) {
		t.Fatal("tested engine refused")
	}
	if engineSupportsDriveReuse(nil) {
		t.Fatal("missing version accepted")
	}
}

func TestOldEngineRetiredDriveRemainsProtected(t *testing.T) {
	s := &DesktopService{profiles: []Profile{{ID: "one", Drive: "Z:"}}, retiredDrives: map[string]bool{"Z:": true}}
	if err := s.mountLocked(context.Background(), "one"); err == nil || !strings.Contains(err.Error(), "其他磁盘") {
		t.Fatal("old-engine protection removed", err)
	}
}

func TestAdoptEngineRefreshesDriveReuseCapability(t *testing.T) {
	s := &DesktopService{retiredDrives: map[string]bool{"Z:": true}}
	s.adoptEngine(&DesktopService{safeDriveReuse: true})
	if !s.safeDriveReuse || len(s.retiredDrives) != 0 {
		t.Fatal("new engine retained old retirement state")
	}
	s.adoptEngine(&DesktopService{safeDriveReuse: false})
	if s.safeDriveReuse {
		t.Fatal("old engine inherited new capability")
	}
}

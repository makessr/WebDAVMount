package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPendingProgramUpgradeBlocksIncompleteAndMalformedRecords(t *testing.T) {
	for _, status := range []string{"prepared", "recovering", "rollback_failed", "complete", "rolled_back", "recovered", "unknown"} {
		t.Run(status, func(t *testing.T) {
			root := t.TempDir()
			backup := filepath.Join(root, "WebDAVMount-upgrade-backup-0123456789abcdef0123456789abcdef")
			os.MkdirAll(backup, 0700)
			os.WriteFile(filepath.Join(backup, "UpgradeRecord.json"), []byte(`{"status":"`+status+`"}`), 0600)
			err := checkPendingProgramUpgrade(root)
			expected := status != "complete" && status != "rolled_back" && status != "recovered"
			if (err != nil) != expected {
				t.Fatal(status, err)
			}
		})
	}
}

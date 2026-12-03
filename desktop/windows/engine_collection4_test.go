package desktop

import "testing"

// TestEngineCapabilityMapping checks that each engine suffix still opens only
// the operations its patch inputs cover.
func TestEngineCapabilityMapping(t *testing.T) {
	cases := []struct {
		version    string
		fileOps    bool
		collection bool
		replace    bool
	}{
		{"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection3", true, false, false},
		{"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection3-replace1", true, false, true},
		{"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection4", true, true, false},
		{"v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection4-replace1", true, true, true},
	}
	for _, c := range cases {
		t.Run(c.version, func(t *testing.T) {
			v := map[string]any{"version": c.version}
			if got := engineSupportsNextcloudFileOperations(v); got != c.fileOps {
				t.Fatalf("file operations = %v, want %v", got, c.fileOps)
			}
			if got := engineSupportsNextcloudCollectionOperations(v); got != c.collection {
				t.Fatalf("collection operations = %v, want %v", got, c.collection)
			}
			if got := engineSupportsProtectedReplace(v); got != c.replace {
				t.Fatalf("protected replace = %v, want %v", got, c.replace)
			}
			if !engineSupportsProtectedWriteback(v) {
				t.Fatal("protected writeback must stay enabled")
			}
		})
	}
}

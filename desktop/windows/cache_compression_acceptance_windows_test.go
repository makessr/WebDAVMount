package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNTFSCompressedCacheAllocationAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_COMPRESSED_CACHE") != "1" {
		t.Skip("opt-in NTFS file compression acceptance")
	}
	root := t.TempDir()
	volume, err := windows.UTF16PtrFromString(filepath.VolumeName(root) + `\`)
	if err != nil {
		t.Fatal(err)
	}
	var fsName [64]uint16
	if err = windows.GetVolumeInformation(volume, nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName))); err != nil {
		t.Fatal(err)
	}
	if windows.UTF16ToString(fsName[:]) != "NTFS" {
		t.Fatal("explicit acceptance requires NTFS")
	}
	path := filepath.Join(root, "压缩缓存.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	format := uint16(1) // COMPRESSION_FORMAT_DEFAULT, only on this fresh fixture.
	var returned uint32
	if err = windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_COMPRESSION, (*byte)(unsafe.Pointer(&format)), uint32(unsafe.Sizeof(format)), nil, 0, &returned, nil); err != nil {
		t.Fatal("fixture compression unavailable", err)
	}
	block := bytes.Repeat([]byte("compressible-fixture-pattern-"), 4096)[:65536]
	const blocks = 64
	expected := sha256.New()
	for i := 0; i < blocks; i++ {
		if _, err = f.Write(block); err != nil {
			t.Fatal(err)
		}
		expected.Write(block)
	}
	if err = f.Sync(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil || attrs&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
		t.Fatal("fixture not compressed", err)
	}
	// An independent Win32 entry point checks the FileCompressionInfo-based
	// production calculation, rather than repeating that same query.
	getSize := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")
	var high uint32
	low, _, callErr := getSize.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == ^uint32(0) {
		t.Fatal("independent size query failed", callErr)
	}
	windowsSize := int64(uint64(high)<<32 | uint64(uint32(low)))
	allocated, err := fileAllocatedBytes(path)
	const logical = int64(blocks * 65536)
	if err != nil || allocated != windowsSize || allocated <= 0 || allocated >= logical {
		t.Fatalf("allocated=%d independent=%d logical=%d: %v", allocated, windowsSize, logical, err)
	}
	s := &DesktopService{cacheRoot: root}
	info, err := s.CacheInfo()
	if err != nil || info.Files != 1 || info.LogicalBytes != logical || info.AllocatedBytes == nil || *info.AllocatedBytes != allocated || info.AllocationWarning != "" {
		t.Fatal("compressed cache statistics mismatch", info, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) != logical || !bytes.Equal(hash[:], expected.Sum(nil)) {
		t.Fatal("allocation scan changed fixture contents")
	}
	report := map[string]any{"status": "PASS", "version": "0.23.1", "filesystem": "NTFS", "logicalBytes": logical, "allocatedBytes": allocated, "independentWin32Bytes": windowsSize, "sha256": hex.EncodeToString(hash[:]), "sourceUnchanged": true, "realUserCacheTouched": false, "scope": "Fresh single NTFS-compressed file and CacheInfo on this machine; not directory inheritance, all compression formats, ReFS/exFAT/network volumes or native UI."}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join("testdata", fmt.Sprintf("compressed-cache-%d.json", time.Now().UnixNano()))
	if err = os.WriteFile(output, b, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("report:", output)
}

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

// This opt-in OS acceptance sets compression on a fresh directory only. Files
// and nested directories must inherit it without per-file compression calls.
func TestNTFSDirectoryCompressionInheritanceAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_COMPRESSED_DIRECTORY") != "1" {
		t.Skip("opt-in NTFS directory compression inheritance acceptance")
	}
	root := t.TempDir()
	volume, err := windows.UTF16PtrFromString(filepath.VolumeName(root) + `\`)
	if err != nil {
		t.Fatal(err)
	}
	var fsName [64]uint16
	if err := windows.GetVolumeInformation(volume, nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName))); err != nil {
		t.Fatal(err)
	}
	if windows.UTF16ToString(fsName[:]) != "NTFS" {
		t.Fatal("explicit acceptance requires NTFS")
	}
	compressed := filepath.Join(root, "继承压缩的缓存")
	if err := os.Mkdir(compressed, 0700); err != nil {
		t.Fatal(err)
	}
	dirPtr, err := windows.UTF16PtrFromString(compressed)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(dirPtr, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	format := uint16(1) // COMPRESSION_FORMAT_DEFAULT on this fixture directory.
	var returned uint32
	err = windows.DeviceIoControl(handle, windows.FSCTL_SET_COMPRESSION,
		(*byte)(unsafe.Pointer(&format)), uint32(unsafe.Sizeof(format)), nil, 0, &returned, nil)
	windows.CloseHandle(handle)
	if err != nil {
		t.Fatal("directory compression unavailable", err)
	}
	nested := filepath.Join(compressed, "中文子目录", "二级")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{compressed, filepath.Dir(nested), nested} {
		ptr, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			t.Fatal(err)
		}
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
			t.Fatalf("directory compression not inherited: %v", err)
		}
	}
	type evidence struct {
		Name        string `json:"name"`
		Logical     int64  `json:"logicalBytes"`
		Allocated   int64  `json:"allocatedBytes"`
		Independent int64  `json:"independentWin32Bytes"`
		SHA256      string `json:"sha256"`
	}
	fixtures := []struct {
		relative string
		data     []byte
	}{
		{"根文件.bin", bytes.Repeat([]byte("directory-inherited-compression!"), 131072)},
		{filepath.Join("中文子目录", "二级", "嵌套文件.bin"), bytes.Repeat([]byte("nested-compression-fixture"), 65536)},
		{filepath.Join("中文子目录", "空文件.bin"), nil},
	}
	getSize := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")
	var records []evidence
	var logicalTotal, allocatedTotal int64
	for _, fixture := range fixtures {
		path := filepath.Join(compressed, fixture.relative)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.Write(fixture.data)
		syncErr := file.Sync()
		closeErr := file.Close()
		if writeErr != nil || syncErr != nil || closeErr != nil {
			t.Fatalf("fixture write: %v %v %v", writeErr, syncErr, closeErr)
		}
		ptr, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
			t.Fatalf("new file did not inherit compression: %v", err)
		}
		var high uint32
		low, _, callErr := getSize.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&high)))
		if uint32(low) == ^uint32(0) {
			t.Fatal("independent size query failed", callErr)
		}
		independent := int64(uint64(high)<<32 | uint64(uint32(low)))
		allocated, err := fileAllocatedBytes(path)
		if err != nil || allocated != independent {
			t.Fatalf("allocation mismatch: production=%d independent=%d: %v", allocated, independent, err)
		}
		logical := int64(len(fixture.data))
		if logical > 0 && (allocated <= 0 || allocated >= logical) {
			t.Fatalf("fixture was not actually compressed: allocated=%d logical=%d", allocated, logical)
		}
		if logical == 0 && allocated != 0 {
			t.Fatal("empty inherited file has unexpected allocation", allocated)
		}
		hash := sha256.Sum256(fixture.data)
		records = append(records, evidence{fixture.relative, logical, allocated, independent, hex.EncodeToString(hash[:])})
		logicalTotal += logical
		allocatedTotal += allocated
	}
	service := &DesktopService{cacheRoot: compressed}
	// Repeated scans must agree with the independent Win32 oracle and leave
	// inherited attributes and every file byte untouched.
	for scan := 0; scan < 2; scan++ {
		info, err := service.CacheInfo()
		if err != nil || info.Files != len(fixtures) || info.LogicalBytes != logicalTotal ||
			info.AllocatedBytes == nil || *info.AllocatedBytes != allocatedTotal || info.AllocationWarning != "" {
			t.Fatalf("directory statistics: %+v: %v", info, err)
		}
		for _, fixture := range fixtures {
			path := filepath.Join(compressed, fixture.relative)
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(data, fixture.data) {
				t.Fatalf("statistics changed fixture contents: %v", err)
			}
			ptr, err := windows.UTF16PtrFromString(path)
			if err != nil {
				t.Fatal(err)
			}
			attrs, err := windows.GetFileAttributes(ptr)
			if err != nil || attrs&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
				t.Fatal("statistics changed inherited compression", err)
			}
		}
	}
	report := map[string]any{
		"status": "PASS", "compiledClientVersion": appVersion, "filesystem": "NTFS",
		"directoryCompressionSetOnly": true, "nestedDirectories": 2, "files": records,
		"logicalBytes": logicalTotal, "allocatedBytes": allocatedTotal,
		"repeatScans": 2, "contentsAndCompressionUnchanged": true, "realUserCacheTouched": false,
		"scope": "Fresh NTFS directory with inherited default compression, nested Unicode paths and an empty file; not WOF, ReFS, exFAT, network volumes, native UI or physical power-off.",
	}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join("testdata", fmt.Sprintf("compressed-directory-cache-%d.json", time.Now().UnixNano()))
	if err := os.WriteFile(output, b, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("report:", output)
}

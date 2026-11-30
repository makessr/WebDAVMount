package desktop

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestMountedArchiveCancelLeavesNoDestination(t *testing.T) {
	base := t.TempDir()
	folder := filepath.Join(base, "测试")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "large.txt"), bytes.Repeat([]byte("测试"), 100000), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	plan, err := planMountedArchive(context.Background(), root, "测试")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target := t.TempDir()
	err = writeMountedArchive(ctx, root, plan, filepath.Join(target, "result.zip"), func(status MountedFileSaveProgress) {
		if status.Bytes > 0 {
			cancel()
		}
	})
	entries, readErr := os.ReadDir(target)
	if err == nil || err.Error() != "操作已取消" || readErr != nil || len(entries) != 0 {
		t.Fatal(err, readErr, entries)
	}
}

func assertMountedZipContents(t *testing.T, filename string, expected map[string][]byte) {
	t.Helper()
	reader, err := zip.OpenReader(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if len(reader.File) != len(expected) {
		var names []string
		for _, entry := range reader.File {
			names = append(names, entry.Name)
		}
		t.Fatalf("unexpected ZIP entries: %q", names)
	}
	for _, entry := range reader.File {
		want, ok := expected[entry.Name]
		if !ok {
			t.Fatal("unexpected ZIP entry", entry.Name)
		}
		delete(expected, entry.Name)
		if want == nil {
			if !entry.FileInfo().IsDir() {
				t.Fatal("ZIP directory missing", entry.Name)
			}
			continue
		}
		f, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("ZIP file differs from source", entry.Name, err)
		}
	}
}

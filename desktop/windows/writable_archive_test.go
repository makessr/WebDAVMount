package desktop

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestWritableArchiveWrongBytesPreserveSession(t *testing.T) {
	dir := t.TempDir()
	s := &DesktopService{dir: dir, cacheRoot: filepath.Join(dir, "cache")}
	p := Profile{ID: "stable-profile"}
	if err := s.reserveWritable(p, ""); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "replacement.zip")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(file)
	entry, err := w.Create("恢复说明.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(entry, "different"); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	plan := writableExportPlan{summarySize: len("authentic"), summaryDigest: sha256.Sum256([]byte("authentic"))}
	if err = s.completeWritableArchive(context.Background(), p, plan, filename); err == nil {
		t.Fatal("accepted replacement ZIP with a valid CRC and matching length")
	}
	if session := s.writable.Load(); session == nil || session.ID != p.ID {
		t.Fatal("invalid ZIP cleared the active journal")
	}
	if _, err = os.Stat(filepath.Join(dir, writableJournal)); err != nil {
		t.Fatal("active journal removed", err)
	}
	if _, err = os.Stat(s.writableEpochPath(p)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed archive rotated the next cache generation", err)
	}
}

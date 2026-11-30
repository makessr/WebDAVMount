package desktop

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProtectedCollectionWinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_COLLECTION_ENGINE")
	if engine == "" {
		t.Skip("requires the isolated directory operation engine")
	}
	root := t.TempDir()
	for _, name := range []string{"left/original/sub", "right", "empty", "keep/sub", "uncertain", "after-remount", "CaseFixture/child"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"left/original/sub/note.txt", "keep/sub/note.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint, err := url.Parse(startConnectionAcceptanceDAV(t, engine, root, "--dir-cache-time", "0s"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	var uncertainDeletes, aliasedMoves, aliasedChecks atomic.Int32
	proxy.ModifyResponse = func(response *http.Response) error {
		request := response.Request
		t.Logf("%s %s depth=%s status=%d", request.Method, request.URL.EscapedPath(), request.Header.Get("Depth"), response.StatusCode)
		if request.Method == "MOVE" && request.URL.Path == "/CaseFixture/" {
			aliasedMoves.Add(1)
		}
		if request.Method == "PROPFIND" && request.URL.Path == "/CASEFIXTURE/" {
			aliasedChecks.Add(1)
		}
		if request.Method == http.MethodDelete && request.URL.Path == "/uncertain/" {
			uncertainDeletes.Add(1)
			response.StatusCode = http.StatusBadGateway
			response.Status = "502 Bad Gateway"
		}
		return nil
	}
	server := httptest.NewServer(proxy)
	defer server.Close()
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) < 2 {
		t.Fatal("requires two unused drive letters", err)
	}
	stateDir := t.TempDir()
	service, err := newDesktop(stateDir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if service != nil {
			service.close()
		}
	}()
	unrelated, err := service.Save(Profile{Name: "Unrelated fixture", URL: server.URL, Drive: drives[1]})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := service.Save(Profile{Name: "Collection fixture", URL: server.URL, Drive: drives[0]})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatal(err)
	}
	local := func(name string) string { return filepath.Join(profile.Drive+"\\", name) }
	if _, err := os.ReadFile(local("left/original/sub/note.txt")); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "WinFsp handle release before rename", func() bool {
		err := os.Rename(local("left/original"), local("left/renamed"))
		if err != nil && !errors.Is(err, windows.ERROR_BUSY) {
			t.Fatal(err)
		}
		return err == nil
	})
	if err := os.Rename(local("left/renamed"), local("right/moved")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "right/moved/sub/note.txt"))
	if err != nil || string(data) != "fixture" {
		t.Fatal("remote contents not preserved", err)
	}
	if _, err := os.Stat(filepath.Join(root, "left/renamed")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("source still exists", err)
	}
	if err := os.Remove(local("keep")); err == nil {
		t.Log("Windows accepted the request before remote validation")
	}
	if _, err := os.Stat(filepath.Join(root, "keep/sub/note.txt")); err != nil {
		t.Fatal("ordinary RemoveDirectory removed a nonempty subtree", err)
	}
	if err := os.Remove(local("empty")); err != nil {
		t.Logf("Windows result for protected empty-directory deletion: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "empty")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("empty directory remained", err)
	}
	stats := service.writableStats(context.Background(), profile).Delete
	if stats.Confirmed != 1 || stats.Unconfirmed != 0 {
		t.Fatalf("unexpected operation feedback: %+v", stats)
	}
	if err := os.Remove(local("uncertain")); err != nil {
		t.Logf("Windows result when the remote response was lost: %v", err)
	}
	if uncertainDeletes.Load() != 1 {
		t.Fatalf("unconfirmed operation sent %d DELETE requests", uncertainDeletes.Load())
	}
	if err := service.Unmount(profile.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatal(err)
	}
	if stats := service.writableStats(context.Background(), profile); !stats.DirectoryReview || stats.Delete.Unconfirmed != 0 {
		t.Fatalf("journal did not survive remount: %+v", stats)
	}
	archive := filepath.Join(t.TempDir(), "pending-review.zip")
	service.chooseMountedArchive = func(string) (string, error) { return archive, nil }
	assertArchiveBlocked := func() {
		t.Helper()
		if result, err := service.ArchiveWritableSession(); err == nil || !strings.Contains(err.Error(), "有目录操作待确认") || result != nil {
			t.Fatalf("pending directory review did not block ending its session: %+v, %v", result, err)
		}
		if session := service.writable.Load(); session == nil {
			t.Fatal("session was cleared while directory review was pending")
		}
		if _, err := os.Stat(archive); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("blocked archive wrote a ZIP: %v", err)
		}
	}
	assertArchiveBlocked()
	service.close()
	assertArchiveBlocked()
	service, err = newDesktop(stateDir, engine)
	if err != nil {
		t.Fatal(err)
	}
	service.chooseMountedArchive = func(string) (string, error) { return archive, nil }
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.Unmount(profile.ID); err != nil {
		t.Fatal(err)
	}
	if service.writable.Load() != nil {
		t.Fatal("expected an idle client with a pending directory review")
	}
	snapshot, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if pending, ok := snapshot["pendingDirectoryReviews"].([]string); !ok || len(pending) != 1 || pending[0] != profile.ID {
		t.Fatalf("unmounted connection was not identified for review: %v", pending)
	}
	assertConnectionChangeBlocked := func(operation string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "有目录操作待确认") {
			t.Fatalf("%s accepted a connection with an unreviewed directory operation: %v", operation, err)
		}
	}
	edit := profile
	edit.Name = "Edited fixture"
	_, err = service.Save(edit)
	assertConnectionChangeBlocked("edit", err)
	assertConnectionChangeBlocked("delete", service.Delete(profile.ID))
	_, err = service.DeleteConnections([]string{unrelated.ID, profile.ID})
	assertConnectionChangeBlocked("batch delete", err)
	if _, err := service.find(profile.ID); err != nil {
		t.Fatal("pending review lost its original connection", err)
	}
	if err := service.Delete(unrelated.ID); err != nil {
		t.Fatal("pending review blocked an unrelated connection", err)
	}
	cacheBefore := service.cacheRoot
	cacheConfig := CacheSettings{BaseDir: t.TempDir(), MaxGiB: service.cacheSettings.MaxGiB}
	cacheAfter, err := service.cachePath(cacheConfig)
	if err != nil {
		t.Fatal(err)
	}
	assertCacheChangeBlocked := func(operation string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "有目录操作待确认") {
			t.Fatalf("%s allowed a cache location change with an unreviewed directory operation: %v", operation, err)
		}
	}
	_, err = service.PreviewCacheMigration(cacheConfig)
	assertCacheChangeBlocked("preview", err)
	_, err = service.MigrateCache(cacheConfig)
	assertCacheChangeBlocked("migration", err)
	assertCacheChangeBlocked("settings", service.SaveCacheSettings(cacheConfig))
	if service.cacheRoot != cacheBefore {
		t.Fatal("blocked cache changes switched the original cache")
	}
	if _, err := os.Stat(cacheAfter); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("blocked cache changes created the target: %v", err)
	}
	limitOnly := service.cacheSettings
	limitOnly.MaxGiB++
	if err := service.SaveCacheSettings(limitOnly); err != nil || service.cacheRoot != cacheBefore {
		t.Fatalf("updating the capacity limit changed or blocked the current path: %v", err)
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatal(err)
	}
	review, err := service.ReviewWritableDirectory(profile.ID)
	if err != nil || review.State != "source-absent" || review.Source != "uncertain" || review.RecordID == "" {
		t.Fatalf("read-only review returned %+v, %v", review, err)
	}
	_ = os.Remove(local("after-remount"))
	if _, err := os.Stat(filepath.Join(root, "after-remount")); err != nil {
		t.Fatal("new deletion ran before the unconfirmed operation was reviewed", err)
	}

	// A fresh observation is required if the source reappears between
	// inspection and confirmation, even if the directory is empty again.
	if err := os.Mkdir(filepath.Join(root, "uncertain"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := service.AcknowledgeWritableDirectory(profile.ID, review.RecordID); err == nil {
		t.Fatal("stale directory review was accepted")
	}
	newReview, err := service.ReviewWritableDirectory(profile.ID)
	if err != nil || newReview.State != "original-matches" || newReview.RecordID == review.RecordID {
		t.Fatalf("changed remote state did not invalidate the review: %+v (%v)", newReview, err)
	}
	if err := service.AcknowledgeWritableDirectory(profile.ID, newReview.RecordID); err != nil {
		t.Fatal(err)
	}
	if status := service.writableStats(context.Background(), profile); status.DirectoryReview {
		t.Fatalf("resolved directory operation is still pending: %+v", status)
	}
	snapshot, err = service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if pending, ok := snapshot["pendingDirectoryReviews"].([]string); !ok || len(pending) != 0 {
		t.Fatalf("acknowledged connection was still advertised for review: %v", pending)
	}
	_ = os.Remove(local("uncertain"))
	if uncertainDeletes.Load() != 1 {
		t.Fatalf("old source callback was replayed: %d DELETE requests", uncertainDeletes.Load())
	}
	_ = os.Remove(local("after-remount"))
	if _, err := os.Stat(filepath.Join(root, "after-remount")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("other directories remained blocked after review", err)
	}
	previousEpoch := service.writable.Load().Epoch
	if result, err := service.ArchiveWritableSession(); err != nil || result == nil {
		t.Fatalf("resolved directory review blocked archiving: %+v, %v", result, err)
	}
	if result, err := service.MigrateCache(cacheConfig); err != nil || result.Phase != "done" || service.cacheRoot != cacheAfter {
		t.Fatalf("resolved directory review blocked cache migration: %+v, %v", result, err)
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatal(err)
	}
	if session := service.writable.Load(); session == nil || session.Epoch == previousEpoch {
		t.Fatal("expected a new cache generation after archiving")
	}

	if status := service.writableStats(context.Background(), profile); !status.DirectoryDelete {
		t.Fatal("candidate directory deletion capability was not advertised")
	}
	if _, err := service.PreviewWritableFolderDelete(profile.ID, ""); err == nil {
		t.Fatal("mount root unexpectedly previewed")
	}
	preview, err := service.PreviewWritableFolderDelete(profile.ID, "keep")
	if err != nil || preview.Files != 1 || preview.Folders != 1 {
		t.Fatalf("unexpected deletion scope: %+v, %v", preview, err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep/sub/note.txt"), []byte("changed since preview"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := service.ConfirmWritableFolderDelete(profile.ID, preview.Path, preview.Token); err == nil {
		t.Fatal("stale deletion preview was accepted")
	}
	preview, err = service.PreviewWritableFolderDelete(profile.ID, "keep")
	if err != nil {
		t.Fatal(err)
	}
	openMember, err := os.Open(local("keep/sub/note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openMember.Read(make([]byte, 1)); err != nil {
		openMember.Close()
		t.Fatal(err)
	}
	confirmErr := service.ConfirmWritableFolderDelete(profile.ID, preview.Path, preview.Token)
	if err := openMember.Close(); err != nil {
		t.Fatal(err)
	}
	if confirmErr == nil || !strings.Contains(confirmErr.Error(), "正在使用的文件") {
		t.Fatalf("expected active cache protection, got %v", confirmErr)
	}
	waitWritableCondition(t, "WinFsp release to finish", func() bool {
		preview, err = service.PreviewWritableFolderDelete(profile.ID, "keep")
		return err == nil
	})
	if err := service.ConfirmWritableFolderDelete(profile.ID, preview.Path, preview.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "keep")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("explicitly confirmed subtree remained", err)
	}
	if err := service.ConfirmWritableFolderDelete(profile.ID, preview.Path, preview.Token); err == nil {
		t.Fatal("preview token was reused")
	}
	if _, err := os.Stat(filepath.Join(root, "right/moved/sub/note.txt")); err != nil {
		t.Fatal("neighboring directory was affected", err)
	}

	if err := service.RenameWritableFolderCase(profile.ID, "CaseFixture", "CASEFIXTURE"); err == nil || !strings.Contains(err.Error(), "无法区分") {
		t.Fatalf("expected the explicit rename to reject a case-insensitive target, got %v", err)
	}
	if aliasedMoves.Load() != 0 || aliasedChecks.Load() == 0 {
		t.Fatalf("case-insensitive target was not checked safely: %d checks, %d moves", aliasedChecks.Load(), aliasedMoves.Load())
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), "CaseFixture") && entry.Name() != "CaseFixture" {
			t.Fatalf("directory spelling changed unexpectedly: %q", entry.Name())
		}
	}
	if err := service.Unmount(profile.ID); err != nil {
		t.Fatal(err)
	}
	edited, err := service.Save(edit)
	if err != nil {
		t.Fatal("acknowledged review blocked editing", err)
	}
	if err := service.Delete(edited.ID); err != nil {
		t.Fatal("acknowledged review blocked deletion", err)
	}
}

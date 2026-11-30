package desktop

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritableExportIncludesOnlyCompleteDirtyFiles(t *testing.T) {
	base := t.TempDir()
	data, meta := filepath.Join(base, "data"), filepath.Join(base, "meta")
	write := func(root, name, value string) {
		t.Helper()
		filename := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(data, "资料/待同步.txt", "draft")
	write(meta, "资料/待同步.txt", `{"Dirty":true,"Size":5,"Rs":[{"Pos":0,"Size":5}]}`)
	write(data, "空文件.txt", "")
	write(meta, "空文件.txt", `{"Dirty":true,"Size":0,"Rs":null}`)
	write(data, "缺数据.txt", "99999")
	write(meta, "缺数据.txt", `{"Dirty":true,"Size":5,"Rs":[{"Pos":1,"Size":4}]}`)
	write(data, "缺索引.txt", "unknown")
	write(data, "损坏索引.txt", "unknown")
	write(meta, "损坏索引.txt", `{`)
	write(data, "已上传.txt", "server")
	write(meta, "已上传.txt", `{"Dirty":false,"Size":6,"Rs":[{"Pos":0,"Size":6}]}`)

	if err := os.MkdirAll(filepath.Join(base, "cache"), 0700); err != nil {
		t.Fatal(err)
	}
	p := Profile{ID: "webdav-preview"}
	service := &DesktopService{dir: base, profiles: []Profile{p}, cacheRoot: filepath.Join(base, "cache")}
	epoch := randomID()
	if err := service.reserveWritable(p, epoch); err != nil {
		t.Fatal(err)
	}
	alias := writableProfile(p, epoch).ID
	for name, source := range map[string]string{"vfs": data, "vfsMeta": meta} {
		root := filepath.Join(service.cacheRoot, name)
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(source, filepath.Join(root, alias)); err != nil {
			t.Fatal(err)
		}
	}
	data = filepath.Join(service.cacheRoot, "vfs", alias)
	meta = filepath.Join(service.cacheRoot, "vfsMeta", alias)
	write(filepath.Join(service.cacheRoot, "vfs", writableProfile(p, "").ID), "旧会话.txt", "old")
	preview, err := service.WritableCachePreview()
	if err != nil || preview.Ready != 2 || preview.Skipped != 3 || len(preview.Items) != 5 {
		t.Fatalf("unexpected preview %+v: %v", preview, err)
	}
	want := map[string]string{
		"资料/待同步.txt": "",
		"空文件.txt":    "",
		"缺索引.txt":    "缺少索引，无法确认内容完整",
		"缺数据.txt":    "缓存内容不完整或不可访问",
		"损坏索引.txt":   "索引无法读取",
	}
	for _, item := range preview.Items {
		if reason, ok := want[item.Path]; !ok || item.Reason != reason {
			t.Fatalf("unexpected preview item %+v", item)
		}
		delete(want, item.Path)
	}
	if session := service.writable.Load(); session == nil || session.Epoch != epoch {
		t.Fatal("preview cleared or rotated writable session")
	}

	plan, err := planWritableExport(context.Background(), data, meta)
	if err != nil || len(plan.entries) != 2 || len(plan.skipped) != 3 || plan.bytes != 5 {
		t.Fatalf("unexpected export plan %+v: %v", plan, err)
	}
	dest := filepath.Join(base, "未上传文件.zip")
	if err := writeWritableExport(context.Background(), data, meta, &plan, dest, false, func(MountedFileSaveProgress) {}); err != nil {
		t.Fatal(err)
	}
	files := readWritebackZip(t, dest)
	empty, exists := files["文件/空文件.txt"]
	if len(files) != 3 || files["文件/资料/待同步.txt"] != "draft" || !exists || empty != "" {
		t.Fatalf("unexpected archive files: %+v", files)
	}
	for _, text := range []string{"跳过 3 项", "缺少索引", "索引无法读取", "缓存内容不完整"} {
		if !strings.Contains(files["恢复说明.txt"], text) {
			t.Fatalf("summary missing %q", text)
		}
	}

	cancelled := filepath.Join(base, "已取消.zip")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := writeWritableExport(ctx, data, meta, &plan, cancelled, false, func(MountedFileSaveProgress) { cancel() }); err == nil {
		t.Fatal("cancelled export succeeded")
	}
	if _, err := os.Stat(cancelled); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled export published an archive")
	}

	changed := filepath.Join(base, "变化中.zip")
	if err := writeWritableExport(context.Background(), data, meta, &plan, changed, false, func(p MountedFileSaveProgress) {
		if p.Index == 1 {
			write(meta, "空文件.txt", `{"Dirty":false,"Size":0}`)
			write(meta, "资料/待同步.txt", `{"Dirty":false,"Size":5}`)
		}
	}); !errors.Is(err, errWritableExportChanged) {
		t.Fatal("archive used stale cache metadata", err)
	}
	if _, err := os.Stat(changed); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed export published a partial archive")
	}
	destEntries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range destEntries {
		if strings.HasPrefix(entry.Name(), ".wdm-save-") {
			t.Errorf("temporary file remains: %s", entry.Name())
		}
	}
}

func readWritebackZip(t *testing.T, filename string) map[string]string {
	t.Helper()
	r, err := zip.OpenReader(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	result := make(map[string]string)
	for _, item := range r.File {
		reader, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		result[item.Name] = string(data)
	}
	return result
}

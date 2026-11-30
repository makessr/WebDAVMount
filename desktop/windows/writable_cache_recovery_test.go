package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWritableCachePreflightRejectsIncompletePairs(t *testing.T) {
	for _, test := range []struct {
		name, metadata             string
		data, wantDirty, wantError bool
	}{
		{name: "valid dirty pair", metadata: `{"Dirty":true,"Size":1,"Rs":[{"Pos":0,"Size":1}]}`, data: true, wantDirty: true},
		{name: "missing metadata", data: true, wantError: true},
		{name: "invalid metadata", metadata: `{"Dirty":true,"Rs":[{"Pos":"broken"}]}`, data: true, wantError: true},
		{name: "missing dirty data", metadata: `{"Dirty":true}`, wantError: true},
		{name: "stale clean metadata", metadata: `{"Dirty":false}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			const alias = "remote"
			for _, sub := range []string{"vfs", "vfsMeta"} {
				if err := os.MkdirAll(filepath.Join(root, sub, alias, "子目录"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			data := filepath.Join(root, "vfs", alias, "子目录", "资料")
			meta := filepath.Join(root, "vfsMeta", alias, "子目录", "资料")
			if test.data {
				if err := os.WriteFile(data, []byte("a"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if test.metadata != "" {
				if err := os.WriteFile(meta, []byte(test.metadata), 0600); err != nil {
					t.Fatal(err)
				}
			}
			dirty, err := scanWritableCache(root, alias, true, nil)
			if (err != nil) != test.wantError || err == nil && dirty != test.wantDirty {
				t.Fatalf("dirty=%v, error=%v", dirty, err)
			}
			if test.name == "valid dirty pair" {
				if _, err := scanWritableCache(root, alias, true, strongEditETag); !errors.Is(err, errWritableLegacy) {
					t.Fatal("legacy pending write was not rejected", err)
				}
				if err := os.WriteFile(meta, []byte(`{"Dirty":true,"WriteNew":true,"Size":1,"Rs":[{"Pos":0,"Size":1}]}`), 0600); err != nil {
					t.Fatal(err)
				}
				if dirty, err := scanWritableCache(root, alias, true, strongEditETag); err != nil || !dirty {
					t.Fatal("known original absence should permit replay", err)
				}
			}
			if test.data {
				got, err := os.ReadFile(data)
				if err != nil || string(got) != "a" {
					t.Fatalf("cache file changed: %q, %v", got, err)
				}
			}
		})
	}
}

func TestS3CacheWriteBase(t *testing.T) {
	for _, test := range []struct {
		name, base string
		valid      bool
	}{
		{"older ETag only", "\"etag\"", true},
		{"opaque version", "\"etag\"\nKL/+_=", true},
		{"null version", "\"etag\"\nnull", true},
		{"missing version", "\"etag\"\n", false},
		{"carriage return", "\"etag\"\nversion\r123", false},
		{"extra separator", "\"etag\"\nversion\n123", false},
		{"weak tag", "W/\"etag\"\nversion", false},
		{"empty tag", "\"\"\nversion", false},
		{"non-ASCII tag", "\"中\"\nversion", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if validS3CacheWriteBase(test.base) != test.valid {
				t.Fatalf("unexpected S3 cache validation for %q", test.base)
			}
		})
	}
	if strongEditETag("\"etag\"\nS3-version") {
		t.Fatal("WebDAV must continue to reject S3 cache validators")
	}
}

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	"webdavmount/internal/updatefeed"
)

func TestPublisherCLIInitPublicPrepare(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "update.key")
	var out bytes.Buffer
	if e := run([]string{"init", "--key", key, "--key-id", "cli-test-v1"}, &out); e != nil {
		t.Fatal(e)
	}
	var pub map[string]string
	if e := json.Unmarshal(out.Bytes(), &pub); e != nil || len(pub["publicKeyHex"]) != 64 || len(pub) != 2 {
		t.Fatal("invalid public output", e)
	}
	first := out.String()
	out.Reset()
	if e := run([]string{"public", "--key", key}, &out); e != nil || first != out.String() {
		t.Fatal("public key not stable", e)
	}
	if e := run([]string{"init", "--key", key, "--key-id", "replacement"}, &out); e == nil {
		t.Fatal("existing key overwritten")
	}
	for _, name := range []string{"WebDAVMount-0.24.1-setup.exe", "WebDAVMount-0.24.1-windows-amd64.zip", "WebDAVMount-0.24.1-reviewed-dependency-sources.zip"} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte("synthetic, never executed"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	config := map[string]any{"baseURL": "https://webdavmount.salanghe.com", "version": "0.24.1", "keyPath": key, "publicKeyHex": pub["publicKeyHex"], "installer": "WebDAVMount-0.24.1-setup.exe", "portable": "WebDAVMount-0.24.1-windows-amd64.zip", "sources": "WebDAVMount-0.24.1-reviewed-dependency-sources.zip", "validDays": 90}
	data, _ := json.Marshal(config)
	path := filepath.Join(dir, "release.json")
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	output := filepath.Join(dir, "upload")
	if e := run([]string{"prepare", "--config", path, "--output", output}, &out); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(output, "webdavmount", "stable", "latest.json")); e != nil {
		t.Fatal(e)
	}
	if e := run([]string{"prepare", "--config", path, "--output", output}, &out); e == nil {
		t.Fatal("existing output overwritten")
	}
	for i, tc := range []struct{ channel, product string }{{"stable-v2", "WebDAVMount"}, {"stable-v3", "MountBridge"}, {"../releases", ""}} {
		config["channel"] = tc.channel
		config["legacyAlias"] = tc.channel == "stable-v3"
		config["baseURL"] = "https://github.com/makessr/WebDAVMount"
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		destination := filepath.Join(dir, "upload-"+string(rune('a'+i)))
		err = run([]string{"prepare", "--config", path, "--output", destination}, &out)
		if tc.product == "" {
			if err == nil {
				t.Fatal("accepted an unsafe channel")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		envelope, err := os.ReadFile(filepath.Join(destination, "webdavmount", tc.channel, "latest.json"))
		if err != nil {
			t.Fatal(err)
		}
		keyBytes, err := hex.DecodeString(pub["publicKeyHex"])
		if err != nil {
			t.Fatal(err)
		}
		manifest, err := updatefeed.Verify(envelope, updatefeed.Policy{Product: tc.product, CurrentVersion: "0.0.0",
			PublicKey: keyBytes, AllowedHosts: []string{"github.com"}, GitHubRepository: "makessr/WebDAVMount", MaxBytes: 1 << 20, Now: time.Now()})
		if err != nil || manifest.URL != "https://github.com/makessr/WebDAVMount/releases/download/v0.24.1/"+tc.product+"-0.24.1-setup.exe" {
			t.Fatal(tc.channel, manifest, err)
		}
		if _, err := os.Stat(filepath.Join(destination, "webdavmount", "stable")); !os.IsNotExist(err) {
			t.Fatal("new channel unexpectedly published the old feed", err)
		}
	}
}

func TestPublisherCLIRejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"public", "--unknown"}, {"init", "unexpected"}, {"prepare", "--config", "relative.json"}} {
		var out bytes.Buffer
		if e := run(args, &out); e == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

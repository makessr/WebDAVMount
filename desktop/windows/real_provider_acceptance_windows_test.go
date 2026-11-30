package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Explicit operator opt-in: real saved credentials stay in memory/DPAPI state.
// This never probes writes on a real provider, nor changes the original state.
func TestRealSavedProvidersReadOnlyAcceptance(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_REAL_PROVIDER") != "1" {
		t.Skip("explicit real-provider acceptance required")
	}
	source := filepath.Join(os.Getenv("APPDATA"), "WebDAVMount", "profiles.enc")
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal("saved profile source unavailable")
	}
	plain, err := crypt(original, true)
	if err != nil {
		t.Fatal("saved profile source cannot decrypt")
	}
	var profiles []Profile
	if json.Unmarshal(plain, &profiles) != nil {
		t.Fatal("saved profile source cannot decode")
	}
	engine, _ := filepath.Abs("bin/rclone.exe")
	var records []map[string]any
	for _, p := range profiles {
		u, e := url.Parse(p.URL)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" {
			continue
		}
		if len(records) == 3 {
			break
		}
		record := map[string]any{"providerIndex": len(records) + 1, "directoryRead": false, "mountedPrefixRead": false, "sourcePrefixMatched": false}
		func() {
			drive := ""
			for c := 'Z'; c >= 'D'; c-- {
				if _, e := os.Stat(string(c) + `:\`); os.IsNotExist(e) {
					drive = string(c) + ":"
					break
				}
			}
			if drive == "" {
				record["failure"] = "no_free_drive"
				return
			}
			s, e := newDesktop(t.TempDir(), engine)
			if e != nil {
				record["failure"] = "isolated_engine_start"
				return
			}
			defer func() {
				s.close()
				deadline := time.Now().Add(10 * time.Second)
				for {
					_, e := os.Stat(drive + `\`)
					if os.IsNotExist(e) {
						record["driveReleased"] = true
						break
					}
					if time.Now().After(deadline) {
						record["driveReleased"] = false
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
			}()
			p.ID = ""
			p.Name = "真实服务商隔离验收"
			p.Drive = drive
			p.AutoMount = false
			p, e = s.Save(p)
			if e != nil {
				record["failure"] = "isolated_profile_save"
				return
			}
			// Save returns a redacted password, use the internal isolated copy
			// only for the independent HTTPS read below; never format it.
			private, e := s.find(p.ID)
			if e != nil {
				record["failure"] = "isolated_profile_lookup"
				return
			}
			if e = s.Mount(p.ID); e != nil {
				record["failure"] = "mount"
				return
			}
			record["mountCreated"] = true
			queue := []string{""}
			selected := ""
			for attempt := 0; attempt < 8 && len(queue) > 0 && selected == ""; attempt++ {
				remote := queue[0]
				queue = queue[1:]
				listing, e := s.Browse(p.ID, remote)
				if e != nil {
					record["failure"] = "directory_read_" + diagnosticCategory(e)
					return
				}
				record["directoryRead"] = true
				items, ok := listing["list"].([]any)
				if !ok {
					record["failure"] = "directory_shape"
					return
				}
				for _, item := range items {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					path, _ := m["Path"].(string)
					if path == "" || filepath.IsAbs(path) || strings.Contains(path, ":") {
						continue
					}
					rel, e := filepath.Rel(drive+`\`, filepath.Join(drive+`\`, filepath.FromSlash(path)))
					if e != nil || rel == ".." || strings.HasPrefix(rel, "..\\") {
						continue
					}
					isDir, _ := m["IsDir"].(bool)
					if isDir {
						if len(queue) < 16 && strings.Count(path, "/") < 3 {
							queue = append(queue, path)
						}
						continue
					}
					size, _ := m["Size"].(float64)
					if size > 0 {
						selected = path
						break
					}
				}
			}
			if selected == "" {
				record["failure"] = "no_file_within_bounded_scan"
				return
			}
			f, e := os.Open(filepath.Join(drive+`\`, filepath.FromSlash(selected)))
			if e != nil {
				record["failure"] = "mounted_open"
				return
			}
			prefix, e := io.ReadAll(io.LimitReader(f, 65536))
			f.Close()
			if e != nil || len(prefix) == 0 {
				record["failure"] = "mounted_prefix_read"
				return
			}
			record["mountedPrefixRead"] = true
			record["readBytes"] = len(prefix)
			base, e := url.Parse(private.URL)
			if e != nil {
				record["failure"] = "source_address"
				return
			}
			fileURL := base.JoinPath(strings.Split(selected, "/")...)
			req, e := http.NewRequest("GET", fileURL.String(), nil)
			if e != nil {
				record["failure"] = "source_request"
				return
			}
			req.SetBasicAuth(private.User, private.Password)
			req.Header.Set("Range", "bytes=0-65535")
			client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
				if len(via) > 5 || r.URL.Scheme != "https" || r.URL.User != nil {
					return http.ErrUseLastResponse
				}
				if r.URL.Host != base.Host {
					r.Header.Del("Authorization")
					r.Header.Del("Cookie")
					r.Header.Del("Proxy-Authorization")
				}
				return nil
			}}
			response, e := client.Do(req)
			if e != nil {
				record["failure"] = "source_https_read"
				return
			}
			defer response.Body.Close()
			if response.StatusCode != 200 && response.StatusCode != 206 {
				record["failure"] = "source_http_status"
				record["httpStatus"] = response.StatusCode
				return
			}
			independent, e := io.ReadAll(io.LimitReader(response.Body, 65536))
			if e != nil || !bytes.Equal(prefix, independent) {
				record["failure"] = "source_prefix_compare"
				return
			}
			record["sourcePrefixMatched"] = true
		}()
		records = append(records, record)
	}
	after, e := os.ReadFile(source)
	unchanged := e == nil && sha256.Sum256(after) == sha256.Sum256(original)
	status := "PASS"
	if len(records) == 0 || !unchanged {
		status = "INCOMPLETE"
	}
	for _, r := range records {
		if r["sourcePrefixMatched"] != true || r["driveReleased"] != true {
			status = "INCOMPLETE"
		}
	}
	report := map[string]any{"status": status, "version": appVersion, "providers": records, "originalProfilesUnchanged": unchanged, "remoteWritesAttempted": false, "scope": "Explicitly authorized existing saved HTTPS profiles, at most three providers/eight directories and 64KiB prefix per provider, isolated service/cache. No real-provider write probe, sleep/network switch, native desktop UI or clean Windows claim."}
	b, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal("report serialization failed")
	}
	output := filepath.Join("testdata", fmt.Sprintf("real-provider-%d.json", time.Now().UnixNano()))
	if e = os.WriteFile(output, b, 0600); e != nil {
		t.Fatal("report write failed")
	}
	t.Log("sanitized report:", output)
	if status != "PASS" {
		t.Fatal("real-provider acceptance incomplete; see sanitized report")
	}
}

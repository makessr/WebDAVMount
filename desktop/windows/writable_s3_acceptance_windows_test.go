package desktop

import (
	"bytes"

	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"webdavmount/internal/providers"
)

type mountedS3Object struct {
	objectTagged, taggingUnavailable bool
	writeID, contentType             string
	data                             []byte
	tag, version                     string
	writes                           int
}

type mountedS3Fixture struct {
	requests                   []string
	multipartID, multipartType string
	mu                         sync.Mutex
	objects                    map[string]mountedS3Object
	parts                      map[int][]byte
	completions                int
	copyRequests               int
	deleteRequests             map[string]int
}

func (f *mountedS3Fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) < 32 {
		f.requests = append(f.requests, r.Method+" "+r.URL.EscapedPath()+" "+r.URL.Query().Get("list-type"))
	}
	if r.Method == http.MethodGet && strings.TrimRight(r.URL.Path, "/") == "/fixture" {
		if r.URL.Query().Has("versioning") {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, "<VersioningConfiguration></VersioningConfiguration>")
			return
		}
		var names []string
		prefix, delimiter := r.URL.Query().Get("prefix"), r.URL.Query().Get("delimiter")
		prefixes := map[string]bool{}
		for key := range f.objects {
			relative, inScope := strings.CutPrefix(key, prefix)
			if !inScope {
				continue
			}
			if delimiter != "" {
				if parent, _, nested := strings.Cut(relative, delimiter); nested {
					prefixes[prefix+parent+delimiter] = true
					continue
				}
			}
			names = append(names, key)
		}
		sort.Strings(names)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprintf(w, "<ListBucketResult><Name>fixture</Name><Prefix>%s</Prefix><IsTruncated>false</IsTruncated>", prefix)
		for _, name := range names {
			o := f.objects[name]
			_, _ = fmt.Fprintf(w, "<Contents><Key>%s</Key><LastModified>2026-11-19T09:00:00.000Z</LastModified><ETag>%s</ETag><Size>%d</Size><StorageClass>STANDARD</StorageClass></Contents>",
				name, o.tag, len(o.data)) // fixture keys and ETags contain no XML delimiters.
		}
		for directory := range prefixes {
			_, _ = fmt.Fprintf(w, "<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>", directory)
		}
		_, _ = io.WriteString(w, "</ListBucketResult>")
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/fixture/")
	o, ok := f.objects[key]
	fail := func(status int, code string) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
	}
	isCreateKey := key == "new.txt" || key == "new-race.txt" || strings.HasPrefix(key, "move-target-") || key == "archive/move-target-cross.txt"
	largeMove := key == "move-target-large.bin"
	multipartKey := key == "stream.bin" || largeMove
	if !ok && !(isCreateKey && r.Method == http.MethodPut) && !(largeMove && r.Method == http.MethodPost) {
		fail(http.StatusNotFound, "NoSuchKey")
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Has("tagging") {
		if o.version != "" {
			w.Header().Set("X-Amz-Version-Id", o.version)
		}
		w.Header().Set("Content-Type", "application/xml")
		if o.taggingUnavailable {
			fail(http.StatusForbidden, "AccessDenied")
			return
		}
		if o.objectTagged {
			_, _ = io.WriteString(w, "<Tagging><TagSet><Tag><Key>review</Key><Value>changed</Value></Tag></TagSet></Tagging>")
			return
		}
		_, _ = io.WriteString(w, "<Tagging><TagSet></TagSet></Tagging>")
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if match := r.Header.Get("If-Match"); match != "" && match != o.tag {
			fail(http.StatusPreconditionFailed, "PreconditionFailed")
			return
		}
		w.Header().Set("ETag", o.tag)
		if o.version != "" {
			w.Header().Set("X-Amz-Version-Id", o.version)
		}
		if o.writeID != "" {
			w.Header().Set("X-Amz-Meta-Webdavmount-Write-Id", o.writeID)
		}
		if o.contentType != "" {
			w.Header().Set("Content-Type", o.contentType)
		}
		http.ServeContent(w, r, key, time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC), bytes.NewReader(o.data))
		return
	}
	if r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "" {
		f.copyRequests++
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprintf(w, "<CopyObjectResult><ETag>%s</ETag><LastModified>2026-11-19T09:00:00Z</LastModified></CopyObjectResult>", o.tag)
		return
	}
	query := r.URL.Query()
	if r.Method == http.MethodDelete && !query.Has("uploadId") {
		f.deleteRequests[key]++
		if r.Header.Get("If-Match") != o.tag || query.Has("versionId") {
			fail(http.StatusPreconditionFailed, "PreconditionFailed")
			return
		}
		delete(f.objects, key)
		if key == "move-source-target-gone.txt" {
			delete(f.objects, "move-target-gone.txt")
		}
		if key == "delete-lost.txt" {
			fail(http.StatusServiceUnavailable, "ServiceUnavailable")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if multipartKey && r.Method == http.MethodPost && query.Has("uploads") {
		f.parts = map[int][]byte{}
		f.multipartID, f.multipartType = r.Header.Get("X-Amz-Meta-Webdavmount-Write-Id"), r.Header.Get("Content-Type")
		_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>fixture-upload</UploadId></InitiateMultipartUploadResult>")
		return
	}
	partCount := 2
	if largeMove {
		partCount = 3
	}
	if multipartKey && r.Method == http.MethodPut && query.Get("uploadId") == "fixture-upload" {
		number, err := strconv.Atoi(query.Get("partNumber"))
		data, readErr := io.ReadAll(io.LimitReader(r.Body, (8<<20)+1))
		if err != nil || readErr != nil || number < 1 || number > partCount || len(data) > 8<<20 || f.parts == nil || r.Header.Get("If-Match") != "" {
			fail(http.StatusBadRequest, "InvalidPart")
			return
		}
		f.parts[number] = data
		w.Header().Set("ETag", fmt.Sprintf("\"part-%d\"", number))
		return
	}
	if r.Method != http.MethodPut && (r.Method != http.MethodPost || !multipartKey || query.Get("uploadId") != "fixture-upload") {
		fail(http.StatusMethodNotAllowed, "MethodNotAllowed")
		return
	}
	o.writes++
	f.objects[key] = o
	if isCreateKey && (ok || r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != "*") || !isCreateKey && (r.Header.Get("If-Match") != o.tag || r.Header.Get("If-None-Match") != "") {
		fail(http.StatusPreconditionFailed, "PreconditionFailed")
		return
	}
	if r.Method == http.MethodPost {
		var complete struct {
			Parts []struct {
				Number int    `xml:"PartNumber"`
				ETag   string `xml:"ETag"`
			} `xml:"Part"`
		}
		if xml.NewDecoder(r.Body).Decode(&complete) != nil || len(complete.Parts) != partCount || len(f.parts) != partCount {
			fail(http.StatusBadRequest, "InvalidPart")
			return
		}
		for index, part := range complete.Parts {
			if part.Number != index+1 || part.ETag != fmt.Sprintf("\"part-%d\"", index+1) {
				fail(http.StatusBadRequest, "InvalidPart")
				return
			}
		}
		o.data = nil
		for number := 1; number <= partCount; number++ {
			o.data = append(o.data, f.parts[number]...)
		}
		o.tag = `"stream-verified-2"`
		f.completions++
		o.writeID, o.contentType = f.multipartID, f.multipartType
		f.objects[key] = o
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, "<CompleteMultipartUploadResult><ETag>&quot;stream-verified-2&quot;</ETag></CompleteMultipartUploadResult>")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1024))
	if err != nil {
		fail(http.StatusBadRequest, "InvalidRequest")
		return
	}
	if key == "move-target-tag-lost.txt" && r.Header.Get("X-Amz-Tagging") != "review=changed" {
		fail(http.StatusBadRequest, "InvalidTag")
		return
	}
	o.writeID, o.contentType = r.Header.Get("X-Amz-Meta-Webdavmount-Write-Id"), r.Header.Get("Content-Type")
	o.data, o.tag = data, `"stored"`
	if o.version != "" {
		o.version = "desktop-after"
		w.Header().Set("X-Amz-Version-Id", o.version)
	}
	f.objects[key] = o
	if key == "unknown.txt" || key == "move-target-lost.txt" {
		fail(http.StatusServiceUnavailable, "ServiceUnavailable")
		return
	}
	w.Header().Set("ETag", o.tag)
}

func TestProtectedS3WinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_S3_ENGINE")
	if engine == "" {
		t.Skip("requires the isolated S3 engine")
	}
	t.Setenv("WEBDAVMOUNT_S3_DELETE_VERIFIED", "1")
	t.Setenv("WEBDAVMOUNT_S3_MOVE_VERIFIED", "1")
	fixture := &mountedS3Fixture{objects: map[string]mountedS3Object{}, deleteRequests: map[string]int{}}
	for _, key := range []string{"single.txt", "stream.bin", "conflict.txt", "unknown.txt", "delete-clean.txt", "delete-lost.txt", "delete-next.txt", "move-source-ok.txt", "move-source-lost.txt", "move-target-existing.txt", "move-source-target-gone.txt"} {
		fixture.objects[key] = mountedS3Object{data: []byte("original contents"), tag: `"original"`}
	}
	fixture.objects["move-source-cross.txt"] = mountedS3Object{data: []byte("cross directory"), tag: `"original-cross"`}
	fixture.objects["move-source-tag-lost.txt"] = mountedS3Object{data: []byte("tagged contents"), tag: `"tagged-original"`, objectTagged: true}
	largeMoveData := bytes.Repeat([]byte{0x78}, (16<<20)+31)
	fixture.objects["move-source-large.bin"] = mountedS3Object{data: largeMoveData, tag: `"original-large"`}
	fixture.objects["archive/neighbor.txt"] = mountedS3Object{data: []byte("neighbor"), tag: `"original-neighbor"`}
	const versionConflict = "version-conflict.txt"
	fixture.objects[versionConflict] = mountedS3Object{data: []byte("original contents"), tag: `"original"`, version: "before-edit"}
	server := httptest.NewServer(fixture)
	defer server.Close()
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) == 0 {
		t.Fatal("requires a free drive letter", err)
	}
	dir := t.TempDir()
	const name = "wdms3candidate-winfsp"
	config := filepath.Join(dir, "fixture.conf")
	content := "[" + name + "]\ntype = s3\nprovider = Other\nendpoint = " + server.URL + "\nregion = us-east-1\naccess_key_id = fixture\nsecret_access_key = fixture\nforce_path_style = true\nno_check_bucket = true\nupload_cutoff = 1MiB\n"
	if err := os.WriteFile(config, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "cache")
	drive := drives[0]
	local := func(key string) string { return filepath.Join(drive+"\\", key) }
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rcAddress := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	start := func(log string) func() {
		t.Helper()
		cmd := exec.Command(engine, "mount", name+":fixture", drive, "--config", config,
			"--cache-dir", cache, "--vfs-cache-mode", "full", "--vfs-write-back", "100ms",
			"--dir-cache-time", "1s", "--log-level", "DEBUG", "--log-file", log, "--rc", "--rc-addr", rcAddress, "--rc-user", "desktop", "--rc-pass", "fixture-review")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		var exitErr error
		go func() { exitErr = cmd.Wait(); close(done) }()
		kill := func() bool {
			_ = cmd.Process.Kill()
			select {
			case <-done:
				return true
			case <-time.After(5 * time.Second):
				return false
			}
		}
		t.Cleanup(func() {
			if !kill() {
				t.Error("candidate mount did not stop")
			}
			if t.Failed() {
				if content, err := os.ReadFile(log); err == nil {
					t.Log(string(content))
				}
			}
		})
		until := time.Now().Add(15 * time.Second)
		for time.Now().Before(until) {
			select {
			case <-done:
				t.Fatal("candidate mount stopped", exitErr)
			default:
			}
			if _, err := os.Stat(local("single.txt")); err == nil {
				return func() {
					if !kill() {
						t.Fatal("candidate mount did not stop")
					}
					waitWritableCondition(t, "candidate drive to disappear", func() bool { _, err := os.Stat(drive + "\\"); return err != nil })
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("candidate drive did not appear")
		return nil
	}

	rcCall := func(endpoint string, input map[string]any) map[string]any {
		t.Helper()
		input["fs"] = name + ":fixture"
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, "http://"+rcAddress+"/"+endpoint, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth("desktop", "fixture-review")
		client := &http.Client{Timeout: 4 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var result map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("engine review endpoint failed: HTTP %d (%v) %v", resp.StatusCode, err, result)
		}
		return result
	}

	stop := start(filepath.Join(dir, "initial.log"))
	changeTimestamp := func(key string) {
		t.Helper()
		stamp := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
		if err := os.Chtimes(local(key), stamp, stamp); err != nil {
			t.Fatalf("change timestamp of %s via the mount: %v", key, err)
		}
		fixture.mu.Lock()
		copies := fixture.copyRequests
		fixture.mu.Unlock()
		if copies != 0 {
			t.Fatalf("timestamp change on %s issued %d remote object copies", key, copies)
		}
		t.Logf("timestamp change on %s issued no remote object copies", key)
	}
	changeTimestamp("single.txt")
	write := func(key string, payload []byte) {
		t.Helper()
		file, err := os.OpenFile(local(key), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := file.Write(payload); err != nil || n != len(payload) {
			_ = file.Close()
			t.Fatalf("write %s via drive: %d, %v", key, n, err)
		}
		fixture.mu.Lock()
		switch key {
		case "conflict.txt", "new-race.txt":
			fixture.objects[key] = mountedS3Object{data: []byte("newer remote contents"), tag: `"other-writer"`}
		case versionConflict:
			remote := fixture.objects[key]
			remote.version = "changed-during-edit"
			fixture.objects[key] = remote
		}
		fixture.mu.Unlock()
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string][]byte{
		"single.txt": []byte("single committed"), "stream.bin": bytes.Repeat([]byte{0x5a}, (8<<20)+43),
		"conflict.txt": []byte("local conflict contents"), "unknown.txt": []byte("local ambiguous contents"),
		"new.txt": []byte("new from drive"), "new-race.txt": []byte("local competing creation"),
		versionConflict: []byte("local edit based on first version"),
	}
	order := []string{"single.txt", "stream.bin", "conflict.txt", "unknown.txt", "new.txt", "new-race.txt", versionConflict}
	pendingKeys := []string{"conflict.txt", "unknown.txt", "new-race.txt", versionConflict}
	for _, key := range order {
		write(key, want[key])
	}
	type state struct {
		Dirty, WriteNeedsReview, WriteNew bool
		WriteBase                         string
	}
	cacheState := func(key string) (state, error) {
		var data state
		content, err := os.ReadFile(filepath.Join(cache, "vfsMeta", name, "fixture", key))
		if err != nil {
			return data, err
		}
		err = json.Unmarshal(content, &data)
		return data, err
	}
	for _, key := range order {
		pending := slices.Contains(pendingKeys, key)
		waitWritableCondition(t, "S3 cache state for "+key, func() bool {
			fixture.mu.Lock()
			writes := fixture.objects[key].writes
			fixture.mu.Unlock()
			st, err := cacheState(key)
			wantWrites := 1
			if key == "conflict.txt" || key == versionConflict {
				wantWrites = 0
			}
			return writes == wantWrites && err == nil && st.Dirty == pending && st.WriteNeedsReview == pending
		})
	}
	changeTimestamp("unknown.txt")
	_ = os.Remove(local("unknown.txt"))
	_ = os.Remove(local("delete-clean.txt"))
	waitWritableCondition(t, "protected delete and pending file guard", func() bool {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		return fixture.deleteRequests["delete-clean.txt"] == 1 && fixture.deleteRequests["unknown.txt"] == 0
	})
	_ = os.Remove(local("delete-lost.txt"))
	waitWritableCondition(t, "delete with lost response", func() bool {
		view := rcCall("vfs/wdm-s3-delete-review", map[string]any{})
		return view["state"] == "absent" && view["path"] == "delete-lost.txt" && view["recordID"] != nil
	})
	verify := func() {
		t.Helper()
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		if fixture.completions != 1 || len(fixture.parts[1]) != 8<<20 || len(fixture.parts[2]) != 43 {
			t.Fatal("WinFsp write did not complete exactly one streamed upload")
		}
		for key, expected := range want {
			o := fixture.objects[key]
			if key == "conflict.txt" || key == "new-race.txt" {
				expected = []byte("newer remote contents")
			}
			wantWrites := 1
			if key == versionConflict {
				expected = []byte("original contents")
				if o.version != "changed-during-edit" {
					t.Fatal("remote version was not retained")
				}
			}
			if key == "conflict.txt" || key == versionConflict {
				wantWrites = 0
			}
			if o.writes != wantWrites || !bytes.Equal(o.data, expected) {
				t.Fatalf("unexpected remote object %s (%d writes)", key, o.writes)
			}
		}
	}
	verify()
	stop()
	restartedLog := filepath.Join(dir, "restart.log")
	stop = start(restartedLog)
	defer stop()
	_ = os.Remove(local("delete-next.txt"))
	pendingDelete := rcCall("vfs/wdm-s3-delete-review", map[string]any{})
	if pendingDelete["state"] != "absent" || pendingDelete["path"] != "delete-lost.txt" {
		t.Fatalf("interrupted S3 deletion review was not restored: %v", pendingDelete)
	}
	fixture.mu.Lock()
	cleanDeletes, lostDeletes, pendingDeletes, nextDeletes := fixture.deleteRequests["delete-clean.txt"], fixture.deleteRequests["delete-lost.txt"], fixture.deleteRequests["unknown.txt"], fixture.deleteRequests["delete-next.txt"]
	fixture.mu.Unlock()
	if cleanDeletes != 1 || lostDeletes != 1 || pendingDeletes != 0 || nextDeletes != 0 {
		t.Fatalf("unexpected remote deletes: clean=%d lost=%d pending=%d next=%d", cleanDeletes, lostDeletes, pendingDeletes, nextDeletes)
	}
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{"recordID": "stale"}); result["state"] != "changed" {
		t.Fatalf("stale deletion review was accepted: %v", result)
	}
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{"recordID": pendingDelete["recordID"]}); result["state"] != "acknowledged" {
		t.Fatalf("deletion review did not finish: %v", result)
	}
	_ = os.Remove(local("delete-next.txt"))
	waitWritableCondition(t, "delete gate reopened after acknowledgement", func() bool {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		return fixture.deleteRequests["delete-next.txt"] == 1
	})
	waitWritableCondition(t, "reloaded attempts to be blocked", func() bool {
		data, _ := os.ReadFile(restartedLog)
		blocked := map[string]bool{}
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.Contains(line, "protected S3 write requires review before another upload") {
				continue
			}
			for _, key := range pendingKeys {
				if strings.Contains(line, key) {
					blocked[key] = true
				}
			}
		}
		return len(blocked) == len(pendingKeys)
	})
	for _, key := range pendingKeys {
		st, err := cacheState(key)
		base := `"original"`
		if key == "new-race.txt" {
			base = ""
		}
		if key == versionConflict {
			base += "\nbefore-edit"
		}
		if err != nil || !st.Dirty || !st.WriteNeedsReview || st.WriteBase != base || st.WriteNew != (key == "new-race.txt") {
			t.Fatalf("pending state not retained for %s: %+v, %v", key, st, err)
		}
		data, err := os.ReadFile(filepath.Join(cache, "vfs", name, "fixture", key))
		if err != nil || !bytes.Equal(data, want[key]) {
			t.Fatalf("local data not retained for %s: %v", key, err)
		}
	}
	verify()

	stats := rcCall("vfs/stats", map[string]any{})
	if disk, ok := stats["diskCache"].(map[string]any); !ok || disk["s3ReviewCount"] != float64(len(pendingKeys)) {
		t.Fatalf("WinFsp pending state not advertised: %v", stats)
	}
	queue := rcCall("vfs/wdm-s3-review", map[string]any{})
	if queue["total"] != float64(len(pendingKeys)) {
		t.Fatalf("wrong review queue: %v", queue)
	}
	conflict := rcCall("vfs/wdm-s3-review", map[string]any{"path": "new-race.txt"})
	if conflict["state"] != "remote-changed" {
		t.Fatalf("another writer's object was not distinguished: %v", conflict)
	}
	if result := rcCall("vfs/wdm-s3-review", map[string]any{"path": versionConflict}); result["state"] != "remote-changed" {
		t.Fatalf("same-ETag version change was not distinguished: %v", result)
	}
	confirmed := rcCall("vfs/wdm-s3-review", map[string]any{"path": "unknown.txt"})
	if confirmed["state"] != "committed" || confirmed["recordID"] == nil {
		t.Fatalf("owned committed object could not be verified: %v", confirmed)
	}
	done := rcCall("vfs/wdm-s3-review", map[string]any{"path": "unknown.txt", "recordID": confirmed["recordID"]})
	if done["state"] != "acknowledged" {
		t.Fatalf("verified mount review could not finish: %v", done)
	}
	remaining := rcCall("vfs/wdm-s3-review", map[string]any{})
	if remaining["total"] != float64(len(pendingKeys)-1) {
		t.Fatalf("other pending files were affected: %v", remaining)
	}
	verify()

	if err := os.Rename(local("move-source-ok.txt"), local("move-target-existing.txt")); err == nil {
		t.Fatal("move replaced an existing object")
	}
	if err := os.Rename(local("move-source-ok.txt"), local("move-target-ok.txt")); err != nil {
		t.Fatal("protected WinFsp move failed", err)
	}
	if err := os.Rename(local("move-source-cross.txt"), local("archive/move-target-cross.txt")); err != nil {
		t.Fatal("protected cross-directory WinFsp move failed", err)
	}
	if data, err := os.ReadFile(local("archive/move-target-cross.txt")); err != nil || string(data) != "cross directory" {
		t.Fatal("cross-directory destination was not visible in the mounted directory", err)
	}
	if err := os.Rename(local("move-source-large.bin"), local("move-target-large.bin")); err != nil {
		t.Fatal("protected multipart WinFsp move failed", err)
	}
	if data, err := os.ReadFile(local("move-target-large.bin")); err != nil || !bytes.Equal(data, largeMoveData) {
		t.Fatal("multipart destination bytes did not match the source", err)
	}
	if err := os.Rename(local("move-source-lost.txt"), local("move-target-lost.txt")); err == nil {
		t.Fatal("lost copy response was reported as a completed move")
	}
	moveState := rcCall("vfs/wdm-s3-delete-review", map[string]any{})
	if moveState["path"] != "move-source-lost.txt" || moveState["target"] != "move-target-lost.txt" ||
		moveState["state"] != "present" || moveState["targetState"] != "present" || moveState["recordID"] == nil {
		t.Fatalf("both ends of interrupted move were not reported: %v", moveState)
	}
	stop()
	defer start(filepath.Join(dir, "move-restart.log"))()
	moveState = rcCall("vfs/wdm-s3-delete-review", map[string]any{})
	if moveState["target"] != "move-target-lost.txt" || moveState["recordID"] == nil {
		t.Fatalf("move record did not survive remount: %v", moveState)
	}
	recoveryPath, _ := moveState["recoveryFile"].(string)
	if data, err := os.ReadFile(recoveryPath); err != nil || string(data) != "original contents" {
		t.Fatalf("the durable copy was not preserved: %v", err)
	}
	fixture.mu.Lock()
	target := fixture.objects["move-target-lost.txt"]
	target.contentType = "application/x-concurrent-metadata"
	fixture.objects["move-target-lost.txt"] = target
	fixture.mu.Unlock()
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{"recordID": moveState["recordID"]}); result["state"] != "changed" {
		t.Fatalf("a metadata-only target rewrite accepted the stale confirmation: %v", result)
	}
	moveState = rcCall("vfs/wdm-s3-delete-review", map[string]any{})
	fixture.mu.Lock()
	target.objectTagged = true
	fixture.objects["move-target-lost.txt"] = target
	fixture.mu.Unlock()
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{"recordID": moveState["recordID"]}); result["state"] != "changed" {
		t.Fatalf("a tag-only update accepted the stale confirmation: %v", result)
	}
	fixture.mu.Lock()
	target.taggingUnavailable = true
	fixture.objects["move-target-lost.txt"] = target
	fixture.mu.Unlock()
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{}); result["recordID"] != nil || result["targetState"] != "unconfirmed" {
		t.Fatalf("move review accepted unreadable destination tags: %v", result)
	}
	fixture.mu.Lock()
	target.taggingUnavailable = false
	fixture.objects["move-target-lost.txt"] = target
	fixture.mu.Unlock()
	moveState = rcCall("vfs/wdm-s3-delete-review", map[string]any{})
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{"recordID": moveState["recordID"]}); result["state"] != "acknowledged" {
		t.Fatalf("move review failed: %v", result)
	}
	if _, err := os.Stat(recoveryPath); err != nil {
		t.Fatalf("acknowledgement removed the local recovery copy: %v", err)
	}
	if err := os.Rename(local("move-source-tag-lost.txt"), local("move-target-tag-lost.txt")); err == nil {
		t.Fatal("move reported success after the destination dropped the copied tags")
	}
	tagReview := rcCall("vfs/wdm-s3-delete-review", map[string]any{})
	if tagReview["state"] != "present" || tagReview["targetState"] != "present" || tagReview["recordID"] == nil {
		t.Fatalf("the tag-preservation failure did not retain both objects: %v", tagReview)
	}
	tagRecovery, _ := tagReview["recoveryFile"].(string)
	if data, err := os.ReadFile(tagRecovery); err != nil || string(data) != "tagged contents" {
		t.Fatalf("the tag-preservation failure did not retain the recovery copy: %v", err)
	}
	fixture.mu.Lock()
	tagDeleteCount := fixture.deleteRequests["move-source-tag-lost.txt"]
	fixture.mu.Unlock()
	if tagDeleteCount != 0 {
		t.Fatal("source was deleted after the service dropped the destination tags")
	}
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{"recordID": tagReview["recordID"]}); result["state"] != "acknowledged" {
		t.Fatalf("tag-preservation review could not be acknowledged: %v", result)
	}
	if err := os.Rename(local("move-source-target-gone.txt"), local("move-target-gone.txt")); err == nil {
		t.Fatal("the move reported success after the target disappeared")
	}
	moveState = rcCall("vfs/wdm-s3-delete-review", map[string]any{})
	if moveState["state"] != "absent" || moveState["targetState"] != "absent" || moveState["target"] != "move-target-gone.txt" {
		t.Fatalf("post-delete destination loss was not visible: %v", moveState)
	}
	recoveryPath, _ = moveState["recoveryFile"].(string)
	if data, err := os.ReadFile(recoveryPath); err != nil || string(data) != "original contents" {
		t.Fatalf("destination loss removed the only remaining copy: %v", err)
	}
	if err := os.WriteFile(recoveryPath, []byte("corrupt fixture snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	if result := rcCall("vfs/wdm-s3-delete-review", map[string]any{}); result["recordID"] != nil || result["recoveryFile"] != nil {
		t.Fatalf("a corrupt recovery snapshot was treated as recoverable: %v", result)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if fixture.deleteRequests["move-source-ok.txt"] != 1 || fixture.deleteRequests["move-source-lost.txt"] != 0 ||
		fixture.deleteRequests["move-source-large.bin"] != 1 || fixture.completions != 2 || len(fixture.parts[3]) != 31 ||
		fixture.deleteRequests["move-source-cross.txt"] != 1 || fixture.objects["archive/neighbor.txt"].writes != 0 ||
		fixture.objects["move-target-ok.txt"].writes != 1 || fixture.objects["move-target-existing.txt"].writes != 0 ||
		fixture.objects["move-target-lost.txt"].writes != 1 || len(fixture.objects["move-source-lost.txt"].data) == 0 {
		t.Fatal("move, lost copy or review changed unexpected remote objects")
	}
	t.Log("Protected rename kept the existing target, and interrupted copy preserved the source and its local snapshot across remount")
}

func TestProtectedS3DesktopWinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_S3_ENGINE")
	if engine == "" {
		t.Skip("requires the isolated S3 engine")
	}
	t.Setenv("WEBDAVMOUNT_S3_PREVIEW", "1")
	t.Setenv("WEBDAVMOUNT_S3_DELETE_VERIFIED", "1")
	fixture := &mountedS3Fixture{objects: map[string]mountedS3Object{
		"unknown.txt":     {data: []byte("original contents"), tag: `"original"`, version: "desktop-before"},
		"delete-lost.txt": {data: []byte("delete from desktop mount"), tag: `"delete-original"`},
	}, deleteRequests: map[string]int{}}
	server := httptest.NewServer(fixture)
	defer server.Close()
	dir := t.TempDir()
	service, err := newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { service.close() }()
	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) == 0 {
		t.Fatal("requires a free drive", err)
	}
	profile, err := service.Save(Profile{
		Name: "S3 candidate", Provider: providers.MinIO, URL: server.URL + "/fixture",
		User: "fixture", Password: "fixture", Drive: drives[0],
	})
	if err != nil {
		t.Fatal(err)
	}
	candidateStatus := func() writableStatus {
		view, err := service.Snapshot()
		if err != nil {
			return writableStatus{}
		}
		status, _ := view["writableStatus"].(writableStatus)
		return status
	}
	defer func() {
		if t.Failed() {
			state, _ := service.call("mount/listmounts", nil)
			t.Logf("mount state: %v", state)
			t.Logf("desktop writable status: %+v", candidateStatus())
			saved, err := service.WritableCachePreview()
			t.Logf("cache preview: %+v (%v)", saved, err)
			fixture.mu.Lock()
			t.Logf("fixture HTTP requests: %v", fixture.requests)
			fixture.mu.Unlock()
		}
	}()
	if !service.s3Preview {
		t.Fatal("desktop did not recognize the candidate engine and opt-in")
	}
	service.s3Preview = false
	if err := service.MountWritable(profile.ID); err == nil {
		t.Fatal("S3 mounted without candidate opt-in")
	}
	service.s3Preview = true
	view, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	candidates, ok := view["s3WritableProfiles"].([]string)
	if !ok || !slices.Contains(candidates, profile.ID) {
		t.Fatal("candidate ability not reported", view["s3WritableProfiles"])
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(profile.Drive+"\\", "unknown.txt")
	payload := []byte("desktop pending edits")
	if err := os.WriteFile(local, payload, 0600); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "desktop S3 review available", func() bool {
		status := candidateStatus()
		fixture.mu.Lock()
		writes := fixture.objects["unknown.txt"].writes
		fixture.mu.Unlock()
		return writes == 1 && status.S3ReviewCount == 1
	})
	view, err = service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	mounts, ok := view["mounts"].([]map[string]any)
	if !ok || len(mounts) != 1 || mounts[0]["ProfileID"] != profile.ID || mounts[0]["Writable"] != true {
		t.Fatal("desktop failed to identify the writable S3 drive", mounts)
	}
	saved, err := service.WritableCachePreview()
	if err != nil || saved.Ready != 1 || len(saved.Items) != 1 || saved.Items[0].Path != "unknown.txt" {
		t.Fatal("pending S3 copy unavailable to the desktop exporter", saved, err)
	}
	if err := service.Unmount(profile.ID); err == nil {
		t.Fatal("desktop unmounted an unresolved writable session")
	}
	staging := filepath.Join(service.cacheRoot, "vfsMeta", ".wdm-s3-writeback")
	service.close()
	staged, err := os.ReadDir(staging)
	if err != nil || len(staged) != 0 {
		t.Fatalf("normal metadata writes should leave an empty staging directory: %v (%v)", staged, err)
	}
	residue := filepath.Join(staging, ".writeback-41732.tmp")
	if err := os.WriteFile(residue, []byte(`{"Dirty":`), 0600); err != nil {
		t.Fatal(err)
	}
	service, err = newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatalf("resume desktop mount with an interrupted S3 metadata write: %v", err)
	}
	if data, err := os.ReadFile(residue); err != nil || string(data) != `{"Dirty":` {
		t.Fatalf("recovery changed the unpublished metadata file: %q (%v)", data, err)
	}
	pending, err := service.ReviewWritableS3(profile.ID, "")
	if err != nil || pending.Total != 1 || !slices.Equal(pending.Paths, []string{"unknown.txt"}) {
		t.Fatal("desktop review queue not restored", pending, err)
	}
	review, err := service.ReviewWritableS3(profile.ID, "unknown.txt")
	if err != nil || review.State != "committed" || review.RecordID == "" {
		t.Fatal("desktop could not verify committed write", review, err)
	}
	if err := service.AcknowledgeWritableS3(profile.ID, review.Path, review.RecordID); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "acknowledged S3 writeback to settle", func() bool {
		status := candidateStatus()
		return status.Known && status.S3ReviewCount == 0 && status.Queued == 0 && status.Uploading == 0
	})
	if data, err := os.ReadFile(local); err != nil || !bytes.Equal(data, payload) {
		t.Fatal("verified S3 file not visible on desktop mount", err)
	}
	deletePath := filepath.Join(profile.Drive+"\\", "delete-lost.txt")
	if err := os.Remove(deletePath); err != nil {
		t.Fatal(err)
	}
	waitWritableCondition(t, "desktop S3 deletion review", func() bool { return candidateStatus().S3DeleteReview })
	if err := service.Unmount(profile.ID); err == nil {
		t.Fatal("desktop ended the session with a pending deletion")
	}
	if err := checkS3DeleteBeforeEnding(profile, service.writable.Load()); err == nil {
		t.Fatal("desktop would archive the session with a pending deletion")
	}
	service.close()
	service, err = newDesktop(dir, engine)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.MountWritable(profile.ID); err != nil {
		t.Fatalf("restore desktop mount with a pending deletion: %v", err)
	}
	if !candidateStatus().S3DeleteReview {
		t.Fatal("desktop did not restore the pending deletion status")
	}
	deleteReview, err := service.ReviewWritableS3Delete(profile.ID, "")
	if err != nil || deleteReview.State != "absent" || deleteReview.RecordID == "" {
		t.Fatal("desktop could not inspect a pending deletion", deleteReview, err)
	}
	deleteReview, err = service.ReviewWritableS3Delete(profile.ID, deleteReview.RecordID)
	if err != nil || deleteReview.State != "acknowledged" {
		t.Fatal("desktop could not acknowledge a pending deletion", deleteReview, err)
	}
	if err := service.Unmount(profile.ID); err != nil {
		t.Fatal(err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	o := fixture.objects["unknown.txt"]
	if o.writes != 1 || o.version != "desktop-after" || !bytes.Equal(o.data, payload) {
		t.Fatal("desktop review changed the committed remote object", o.writes, o.version)
	}
	if _, present := fixture.objects["delete-lost.txt"]; present || fixture.deleteRequests["delete-lost.txt"] != 1 {
		t.Fatal("desktop delete did not execute exactly once", fixture.deleteRequests["delete-lost.txt"])
	}
}

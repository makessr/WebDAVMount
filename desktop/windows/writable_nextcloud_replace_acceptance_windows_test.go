//go:build windows

package desktop

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// replaceFixture is a minimal WebDAV server that enforces conditional PUT, MOVE
// and DELETE the way a Nextcloud mount expects, with an ETag per write.
type replaceFixture struct {
	mu      sync.Mutex
	content map[string]string
	tags    map[string]string
	serial  int
}

func newReplaceFixture(files map[string]string) *replaceFixture {
	f := &replaceFixture{content: map[string]string{}, tags: map[string]string{}}
	for name, body := range files {
		f.store(f.etagLocked(), name, body)
	}
	return f
}

func (f *replaceFixture) etagLocked() string {
	f.serial++
	return fmt.Sprintf("\"v%d\"", f.serial)
}

func (f *replaceFixture) store(tag, name, body string) {
	f.content[name] = body
	f.tags[name] = tag
}

// put writes a file as an out-of-band client, bypassing the mount.
func (f *replaceFixture) put(name, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.store(f.etagLocked(), name, body)
}

func (f *replaceFixture) body(name string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.content[name]
	return body, ok
}

func (f *replaceFixture) tag(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tags[name]
}

const fixturePrefix = "/dav/files/mount"

// strip removes the Nextcloud files prefix that the vendor requires.
func (f *replaceFixture) strip(name string) string {
	name = strings.TrimPrefix(name, fixturePrefix)
	if name == "" {
		name = "/"
	}
	return name
}

func (f *replaceFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := f.strip(r.URL.Path)
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("DAV", "1, 2")
		w.WriteHeader(http.StatusOK)
	case "PROPFIND":
		f.propfind(w, r, name)
	case http.MethodGet, http.MethodHead:
		f.get(w, r, name)
	case http.MethodPut:
		f.putRequest(w, r, name)
	case "MOVE":
		f.move(w, r, name)
	case http.MethodDelete:
		f.delete(w, r, name)
	case "MKCOL":
		w.WriteHeader(http.StatusCreated)
	default:
		http.Error(w, "unsupported", http.StatusMethodNotAllowed)
	}
}

func (f *replaceFixture) propfind(w http.ResponseWriter, r *http.Request, name string) {
	f.mu.Lock()
	body, exists := f.content[name]
	tag := f.tags[name]
	names := make([]string, 0, len(f.content))
	for child := range f.content {
		names = append(names, child)
	}
	f.mu.Unlock()
	isDir := name == "/" || !exists
	if !isDir && r.Header.Get("Depth") == "0" {
		writeMultiStatus(w, []propEntry{{name: name, tag: tag, size: len(body)}})
		return
	}
	if !isDir {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	entries := []propEntry{}
	for _, child := range names {
		if filepath.Dir(child) != filepath.Clean(name) && name != "/" {
			continue
		}
		if name == "/" && strings.Count(child, "/") != 1 {
			continue
		}
		f.mu.Lock()
		entries = append(entries, propEntry{name: child, tag: f.tags[child], size: len(f.content[child])})
		f.mu.Unlock()
	}
	writeMultiStatus(w, entries)
}

type propEntry struct {
	name string
	tag  string
	size int
}

func writeMultiStatus(w http.ResponseWriter, entries []propEntry) {
	type response struct {
		XMLName  xml.Name `xml:"response"`
		Href     string   `xml:"href"`
		Propstat struct {
			Prop struct {
				LastModified string `xml:"getlastmodified"`
				Length       string `xml:"getcontentlength,omitempty"`
				Tag          string `xml:"getetag"`
				ResourceType struct {
					Collection *struct{} `xml:"collection,omitempty"`
				} `xml:"resourcetype"`
			} `xml:"prop"`
			Status string `xml:"status"`
		} `xml:"propstat"`
	}
	type multi struct {
		XMLName  xml.Name   `xml:"DAV: multistatus"`
		Response []response `xml:"response"`
	}
	m := multi{}
	for _, entry := range entries {
		resp := response{Href: fixturePrefix + entry.name}
		resp.Propstat.Prop.LastModified = time.Now().UTC().Format(http.TimeFormat)
		resp.Propstat.Prop.Tag = entry.tag
		if entry.name == "/" {
			resp.Propstat.Prop.ResourceType.Collection = &struct{}{}
		} else {
			resp.Propstat.Prop.Length = fmt.Sprint(entry.size)
		}
		resp.Propstat.Status = "HTTP/1.1 200 OK"
		m.Response = append(m.Response, resp)
	}
	out, err := xml.Marshal(m)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(out)
}

func (f *replaceFixture) get(w http.ResponseWriter, r *http.Request, name string) {
	f.mu.Lock()
	body, exists := f.content[name]
	tag := f.tags[name]
	f.mu.Unlock()
	if !exists {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("ETag", tag)
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, body)
	}
}

func (f *replaceFixture) putRequest(w http.ResponseWriter, r *http.Request, name string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	current, exists := f.tags[name]
	ifNoneMatch := r.Header.Get("If-None-Match")
	ifMatch := r.Header.Get("If-Match")
	failure := (ifNoneMatch == "*" && exists) || (ifMatch != "" && ifMatch != current)
	if !failure {
		f.store(f.etagLocked(), name, string(body))
	}
	tag := f.tags[name]
	f.mu.Unlock()
	if failure {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	w.Header().Set("ETag", tag)
	if exists {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (f *replaceFixture) move(w http.ResponseWriter, r *http.Request, name string) {
	destination := r.Header.Get("Destination")
	target := ""
	if destination != "" {
		if parsed, err := url.Parse(destination); err == nil {
			target = f.strip(parsed.Path)
		}
	}
	if target == "" {
		http.Error(w, "missing destination", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	sourceTag, sourceExists := f.tags[name]
	_, targetExists := f.tags[target]
	ifMatch := r.Header.Get("If-Match")
	overwrite := r.Header.Get("Overwrite")
	failure := !sourceExists ||
		(ifMatch != "" && ifMatch != sourceTag) ||
		(targetExists && overwrite == "F")
	if !failure {
		body := f.content[name]
		delete(f.content, name)
		delete(f.tags, name)
		f.store(f.etagLocked(), target, body)
	}
	f.mu.Unlock()
	if failure {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	w.Header().Set("ETag", f.tag(target))
	w.WriteHeader(http.StatusCreated)
}

func (f *replaceFixture) delete(w http.ResponseWriter, r *http.Request, name string) {
	f.mu.Lock()
	tag, exists := f.tags[name]
	ifMatch := r.Header.Get("If-Match")
	failure := !exists || (ifMatch != "" && ifMatch != tag)
	if !failure {
		delete(f.content, name)
		delete(f.tags, name)
	}
	f.mu.Unlock()
	if failure {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// TestNextcloudReplaceSaveWinFsp mounts the replace-save candidate engine over a
// conditional WebDAV server and checks that a temporary file renamed onto an
// existing target only replaces the version the mount observed.
func TestNextcloudReplaceSaveWinFsp(t *testing.T) {
	engine := os.Getenv("WEBDAVMOUNT_REPLACE_ENGINE")
	if engine == "" {
		t.Skip("set WEBDAVMOUNT_REPLACE_ENGINE to the -collection3-replace1 rclone.exe")
	}
	if _, err := os.Stat(engine); err != nil {
		t.Fatalf("engine binary: %v", err)
	}
	fixture := newReplaceFixture(map[string]string{
		"/target.txt":   "old version",
		"/existing.txt": "original contents",
	})
	server := httptest.NewServer(fixture)
	defer server.Close()

	drives, err := connectionCopyDrives(nil)
	if err != nil || len(drives) == 0 {
		t.Fatal("requires a free drive letter", err)
	}
	drive := drives[0]
	local := func(name string) string { return filepath.Join(drive+"\\", name) }
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	const profile = "wdmwrite-nextcloudreplace"
	conf := filepath.Join(dir, "test.conf")
	obscure := exec.Command(engine, "obscure", "-")
	obscure.Stdin = strings.NewReader("mount\n")
	obscured, err := obscure.Output()
	if err != nil {
		t.Fatal(err)
	}
	config := "[" + profile + "]\ntype = webdav\nurl = " + server.URL + fixturePrefix + "\nvendor = nextcloud\nuser = mount\npass = " + strings.TrimSpace(string(obscured)) + "\n"
	if err := os.WriteFile(conf, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "mount.log")
	cmd := exec.Command(engine, "mount", profile+":", drive, "--config", conf,
		"--cache-dir", cache, "--vfs-cache-mode", "full", "--vfs-write-back", "45s",
		"--dir-cache-time", "1s", "--attr-timeout", "1s", "--no-modtime",
		"--log-level", "DEBUG", "--log-file", log)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("replace candidate mount did not stop")
		}
		if t.Failed() {
			if content, err := os.ReadFile(log); err == nil {
				t.Log(string(content))
			}
		}
	})
	waitWritableCondition(t, "replace drive to appear", func() bool {
		select {
		case <-done:
			t.Fatal("replace candidate exited before the drive appeared")
		default:
		}
		_, err := os.Stat(local("target.txt"))
		return err == nil
	})

	if body, err := os.ReadFile(local("target.txt")); err != nil || string(body) != "old version" {
		t.Fatalf("failed to read the target: %q %v", body, err)
	}

	if err := os.WriteFile(local("save.tmp"), []byte("replaced contents"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(local("save.tmp"), local("target.txt")); err != nil {
		t.Fatalf("rename onto an existing target failed: %v", err)
	}
	waitWritableCondition(t, "replaced content to become visible", func() bool {
		body, err := os.ReadFile(local("target.txt"))
		return err == nil && string(body) == "replaced contents"
	})
	if body, _ := fixture.body("/target.txt"); body != "replaced contents" {
		t.Fatalf("remote target holds %q", body)
	}

	// A remote edit after the mount read the target must surface as a conflict
	// rather than being overwritten.
	fixture.put("/target.txt", "third party")
	if err := os.WriteFile(local("save2.tmp"), []byte("must not land"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(local("save2.tmp"), local("target.txt")); err == nil {
		t.Fatal("rename onto a remotely edited target must fail")
	}
	if body, _ := fixture.body("/target.txt"); body != "third party" {
		t.Fatalf("conflicting rename changed the remote target to %q", body)
	}
	if _, err := os.Stat(local("save2.tmp")); err != nil {
		t.Fatalf("failed replace lost the staged content: %v", err)
	}
}

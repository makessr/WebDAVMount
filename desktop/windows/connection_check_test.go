package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestConnectionCheckSeparatesMountAndRemote(t *testing.T) {
	service := favoriteTestService(t)
	service.done = make(chan struct{})
	service.profiles = append(service.profiles, Profile{ID: "outside", Drive: "X:"})
	service.profiles[1].Drive = service.profiles[0].Drive
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mount/listmounts" {
			w.Write([]byte(`{"mountPoints":[{"MountPoint":"Z:","Fs":"one:"}]}`))
			return
		}
		var request struct{ FS string }
		if r.URL.Path != "/operations/list" || json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests = append(requests, request.FS)
		if request.FS == "one:" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"synthetic private detail"}`))
			return
		}
		w.Write([]byte(`{"list":[]}`))
	}))
	defer server.Close()
	service.addr, service.client = server.URL, server.Client()
	items, err := service.CheckConnections([]string{"two", "one"})
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	if items[0].State != "failed" || items[0].Mount != "已挂载" || items[0].Message != connectionCheckMessage("authentication_or_permission") ||
		items[1].State != "success" || items[1].Mount != "盘符被其他挂载占用" {
		t.Fatal(items)
	}
	if !reflect.DeepEqual(requests, []string{"one:", "two:"}) {
		t.Fatal(requests)
	}
}

func TestConnectionCheckCancelStopsRemainingRequests(t *testing.T) {
	service := favoriteTestService(t)
	service.done = make(chan struct{})
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mount/listmounts" {
			w.Write([]byte(`{"mountPoints":[]}`))
			return
		}
		var request struct{ FS string }
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.FS != "one:" {
			t.Error("unexpected directory request", request.FS)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		close(entered)
		<-r.Context().Done()
	}))
	defer server.Close()
	service.addr, service.client = server.URL, server.Client()
	go func() {
		<-entered
		if got := service.ConnectionCheckProgress(); got != (ConnectionCheckProgress{Total: 2, Active: true}) {
			t.Error("progress unavailable during pending remote request", got)
		}
		service.CancelOperation()
	}()
	items, err := service.CheckConnections([]string{"one", "two"})
	if err != nil || len(items) != 2 || items[0].Message != "检查已取消" ||
		items[1].State != "skipped" || items[1].CheckedAt != "" {
		t.Fatal(items, err)
	}
	if got := service.ConnectionCheckProgress(); got != (ConnectionCheckProgress{Completed: 2, Total: 2}) {
		t.Fatal("progress did not settle", got)
	}
	if report := service.ConnectionCheckHistory(); report.Warning != "" || len(report.Entries) != 0 {
		t.Fatal("a completely canceled check created a history entry", report)
	}
}

func TestConnectionCheckReportExportsOnlyFixedStates(t *testing.T) {
	s := &DesktopService{}
	path := filepath.Join(t.TempDir(), "check.json")
	dialogs := 0
	s.chooseCheckReportFile = func() (string, error) { dialogs++; return path, nil }
	for _, invalid := range []ConnectionCheckReportRow{
		{State: "https://private.example.test", Mount: "未挂载"},
		{State: "failed", Mount: "secret account"},
	} {
		if _, err := s.ExportConnectionCheckReport([]ConnectionCheckReportRow{invalid}); err == nil || dialogs != 0 {
			t.Fatal("unapproved data reached save dialog", err)
		}
	}
	rows := []ConnectionCheckReportRow{{State: "failed", Mount: "未挂载"}, {State: "success", Mount: "已挂载"}}
	if saved, err := s.ExportConnectionCheckReport(rows); err != nil || saved != path {
		t.Fatal(saved, err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(first, &data); err != nil || len(data) != 2 || data["results"] == nil || data["appVersion"] == nil {
		t.Fatal("unexpected report fields", string(first), err)
	}
	if _, err := s.ExportConnectionCheckReport(rows[:1]); err == nil {
		t.Fatal("report overwrite accepted")
	}
	second, err := os.ReadFile(path)
	if err != nil || string(first) != string(second) {
		t.Fatal("original report changed", err)
	}
}

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEngineResponseLimitRejectsOversizeTrailingAndNull(t *testing.T) {
	for _, input := range []string{`{"value":"` + strings.Repeat("x", 1024) + `"}`, `null`, `{} {}`, `{bad}`, `{} ` + strings.Repeat(" ", 1024)} {
		if _, err := decodeEngineResponse(strings.NewReader(input), 1024); err == nil {
			t.Fatal("accepted invalid or oversized response")
		}
	}
	if result, err := decodeEngineResponse(strings.NewReader(`{"value":1}`), 1024); err != nil || result["value"] != float64(1) {
		t.Fatal(result, err)
	}
}
func TestLargeDirectoryResponse100000EntriesBeyondOldLimit(t *testing.T) {
	var data bytes.Buffer
	data.WriteString(`{"list":[`)
	for i := 0; i < 100000; i++ {
		if i > 0 {
			data.WriteByte(',')
		}
		name := fmt.Sprintf("中文文件-%06d-长文件名与特殊字符测试-这是大目录元数据验证.txt", i)
		encoded, _ := json.Marshal(map[string]any{"Name": name, "Path": name, "Size": i, "IsDir": false, "ModTime": "2026-11-16T00:00:00Z", "MimeType": "text/plain"})
		data.Write(encoded)
	}
	data.WriteString(`]}`)
	if data.Len() <= 16<<20 {
		t.Fatal("fixture does not exceed old limit")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body); w.Write(data.Bytes()) }))
	defer server.Close()
	s := &DesktopService{addr: server.URL, client: server.Client()}
	result, err := s.callContext(context.Background(), "operations/list", nil)
	if err != nil {
		t.Fatal(err)
	}
	items := result["list"].([]any)
	if len(items) != 100000 || items[99999].(map[string]any)["Size"] != float64(99999) {
		t.Fatal("listing incomplete")
	}
	if _, err = s.callContext(context.Background(), "core/version", nil); err == nil {
		t.Fatal("non-directory result bypasses smaller limit")
	}
	t.Logf("100000 entries, %d JSON bytes preserved", data.Len())
}

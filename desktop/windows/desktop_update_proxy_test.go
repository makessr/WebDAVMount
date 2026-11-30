package desktop

import (
	"net/url"
	"testing"
)

func TestWindowsUpdateProxyParsingAndBypass(t *testing.T) {
	target, _ := url.Parse("https://updates.example.com/setup.exe")
	for _, test := range []struct {
		proxy, bypass, expected string
		invalid                 bool
	}{
		{"127.0.0.1:12345", "", "http://127.0.0.1:12345", false},
		{"http=127.0.0.1:1;https=127.0.0.1:2", "", "http://127.0.0.1:2", false},
		{"socks5://127.0.0.1:12345", "", "socks5://127.0.0.1:12345", false},
		{"127.0.0.1:12345", "*.example.com", "", false},
		{"127.0.0.1:12345", "updates.example.com;localhost", "", false},
		{"http=127.0.0.1:1", "", "", false},
		{"http://user:password@127.0.0.1:1", "", "", true},
		{"http://127.0.0.1:1/?token=private", "", "", true},
		{"file:///private", "", "", true},
	} {
		proxy, e := windowsUpdateProxyURL(target, test.proxy, test.bypass)
		if (e != nil) != test.invalid {
			t.Fatal("proxy validation differs", test.invalid, e)
		}
		actual := ""
		if proxy != nil {
			actual = proxy.String()
		}
		if actual != test.expected {
			t.Fatal("proxy mapping or bypass differs")
		}
	}
	local, _ := url.Parse("https://intranet/setup.exe")
	if proxy, e := windowsUpdateProxyURL(local, "127.0.0.1:12345", "<local>"); e != nil || proxy != nil {
		t.Fatal("local bypass ignored")
	}
}

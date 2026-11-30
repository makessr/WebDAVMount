package desktop

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"webdavmount/internal/providers"
)

func TestAWSObjectSessionTokenOnSignedRequest(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			t.Error("unexpected write request")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if strings.TrimRight(r.URL.Path, "/") != "/test-bucket" ||
			r.Header.Get("X-Amz-Security-Token") != "fixture-session-token" ||
			!strings.Contains(r.Header.Get("Authorization"), "Credential=fixture-key/") ||
			!strings.Contains(r.Header.Get("Authorization"), "/eu-west-3/s3/aws4_request") {
			t.Error("missing signed temporary credentials, region or selected bucket")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>test-bucket</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>`)
	}))
	t.Cleanup(server.Close)
	service := migrationTestDesktop(t)
	profile, err := service.Save(Profile{Provider: providers.AWS, Name: "Synthetic S3", Drive: "W:",
		URL: server.URL + "/test-bucket", User: "fixture-key", Password: "fixture-secret",
		Storage: &providers.ObjectOptions{Mode: "session", Region: "eu-west-3", SessionToken: "fixture-session-token"}})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Storage.SessionToken != "" || profile.Password != "" {
		t.Fatal("credentials were returned to the client")
	}
	if _, err = service.Browse(profile.ID, ""); err != nil || requests.Load() == 0 {
		t.Fatal("rclone did not read the bucket over the local S3 protocol", err)
	}
}

func TestAzureSASConnectionsUseSeparateProxies(t *testing.T) {
	const host = "fixture.blob.core.windows.net"
	var requests atomic.Int32
	hosts := []string{host}
	server, ca := localTLSFixture(t, hosts, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
			strings.TrimRight(r.URL.Path, "/") != "/test-container" ||
			r.URL.Query().Get("sig") != "fixture-sas" || r.URL.Query().Get("sr") != "c" ||
			r.Header.Get("Authorization") != "" {
			t.Error("Azure request did not use the expected container-scoped SAS")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<EnumerationResults ContainerName="test-container"><Blobs></Blobs><NextMarker></NextMarker></EnumerationResults>`)
	}))
	var hits [2]atomic.Int32
	proxies := [2]*httptest.Server{
		localTLSFixtureTunnel(t, hosts, server.Listener.Addr().String(), &hits[0]),
		localTLSFixtureTunnel(t, hosts, server.Listener.Addr().String(), &hits[1]),
	}
	// Any accidental fallback remains on loopback and cannot contact Azure.
	t.Setenv("HTTPS_PROXY", proxies[0].URL)
	t.Setenv("NO_PROXY", "")
	service := migrationTestDesktop(t)
	for i, proxy := range proxies {
		address, portText, err := net.SplitHostPort(proxy.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			t.Fatal(err)
		}
		profile, err := service.Save(Profile{Provider: providers.Azure, Name: "Synthetic Azure", Drive: "W:",
			URL: "https://" + host + "/test-container", User: "fixture", Password: "?sr=c&sig=fixture-sas",
			Storage: &providers.ObjectOptions{Mode: "sas"},
			Proxy:   &ProxySettings{Mode: "manual", Protocol: "http", Host: address, Port: port}})
		if err != nil {
			t.Fatal(err)
		}
		// Trust the ephemeral fixture only in this private RC remote.
		_, err = service.call("config/update", map[string]any{"name": profile.ID,
			"parameters": map[string]string{"override.ca_cert": ca}, "opt": map[string]bool{"nonInteractive": true}})
		if err != nil {
			t.Fatal(err)
		}
		before := hits[i].Load()
		if _, err = service.Browse(profile.ID, ""); err != nil {
			t.Fatal("Azure SAS listing failed", err)
		}
		if hits[i].Load() == before {
			t.Fatalf("Azure connection %d ignored its assigned proxy", i+1)
		}
	}
	if requests.Load() < 2 {
		t.Fatal("the fixture did not receive both SAS-authenticated requests")
	}
}

func localTLSFixture(t *testing.T, hosts []string, handler http.Handler) (*httptest.Server, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: hosts,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "fixture-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, ca
}

func localTLSFixtureTunnel(t *testing.T, hosts []string, origin string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	allowed := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		allowed[host+":443"] = true
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || !allowed[r.Host] {
			t.Error("unexpected destination through the local test proxy")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		target, err := net.DialTimeout("tcp", origin, 2*time.Second)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer target.Close()
		client, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer client.Close()
		hits.Add(1)
		if _, err = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil || rw.Flush() != nil {
			t.Error("could not establish local test tunnel")
			return
		}
		go func() {
			_, _ = io.Copy(target, rw)
			target.Close()
		}()
		_, _ = io.Copy(client, target)
	}))
	t.Cleanup(server.Close)
	return server
}

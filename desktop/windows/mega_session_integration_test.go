package desktop

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"webdavmount/internal/providers"
)

// Use only synthetic accounts and a loopback HTTP endpoint. The actual
// bundled rclone performs login and decodes the folder attributes.
func TestMEGASessionSurvivesEngineRestart(t *testing.T) {
	engine, err := filepath.Abs("bin/rclone.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(engine); os.IsNotExist(err) {
		t.Skip("needs the bundled rclone engine")
	}
	const password = "fixture-local-only-password"
	const code = "024680"
	const folder = "恢复测试目录"
	salt := []byte("fixture-v2-salt!")
	login, sid, listing := megaSessionFixture(t, password, salt, folder)
	var logins, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sc":
			_ = json.NewEncoder(w).Encode(map[string]string{"w": "http://" + r.Host + "/wait"})
		case "/wait":
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		case "/cs":
			var commands []map[string]any
			if err := json.NewDecoder(r.Body).Decode(&commands); err != nil || len(commands) != 1 {
				t.Error("invalid local MEGA request", err)
				http.Error(w, "invalid fixture request", http.StatusBadRequest)
				return
			}
			switch commands[0]["a"] {
			case "us0":
				_ = json.NewEncoder(w).Encode([]map[string]any{{"v": 2, "s": base64.RawURLEncoding.EncodeToString(salt)}})
			case "us":
				if commands[0]["mfa"] != code || logins.Add(1) != 1 {
					t.Error("login repeated or missing the expected one-time code")
					_, _ = io.WriteString(w, `[-26]`)
					return
				}
				_, _ = w.Write(login)
			case "f":
				if r.URL.Query().Get("sid") != sid {
					t.Error("missing the original session in the directory request")
					_, _ = io.WriteString(w, `[-15]`)
					return
				}
				reads.Add(1)
				_, _ = w.Write(listing)
			default:
				t.Error("unexpected MEGA fixture command")
				_, _ = io.WriteString(w, `[-2]`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("X_MEGA_API_URL", server.URL)
	state := t.TempDir()

	requireFolder := func(s *DesktopService, id string) {
		t.Helper()
		result, err := s.Browse(id, "")
		if err != nil {
			t.Fatal("read folder through the real engine", err)
		}
		items, _ := result["list"].([]any)
		if len(items) != 1 {
			t.Fatal("expected one fixture folder")
		}
		item, _ := items[0].(map[string]any)
		if item["Name"] != folder || item["IsDir"] != true {
			t.Fatal("decrypted fixture folder was missing")
		}
	}
	var id string
	func() {
		s, err := newDesktop(state, engine)
		if err != nil {
			t.Fatal(err)
		}
		defer s.close()
		saved, err := s.SaveMEGAConnection(Profile{Provider: providers.MEGA, Name: "本地测试",
			User: "fixture@example.test", Password: password, Drive: "W:"}, code)
		if err != nil {
			t.Fatal("save authenticated MEGA connection", err)
		}
		id = saved.ID
		cfg, err := s.call("config/get", map[string]string{"name": id})
		if err != nil || cfg["2fa"] != nil || cfg["session_id"] != sid {
			t.Fatal("live configuration did not retain only the session", err)
		}
		requireFolder(s, id)
	}()
	firstReads := reads.Load()
	s, err := newDesktop(state, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	requireFolder(s, id)
	if logins.Load() != 1 || reads.Load() <= firstReads {
		t.Fatal("the reopened engine did not use the first login's stored session")
	}
}

func megaSessionFixture(t *testing.T, password string, salt []byte, folder string) ([]byte, string, []byte) {
	t.Helper()
	encode := base64.RawURLEncoding.EncodeToString
	master := []byte("0123456789abcdef")
	key := []byte("fedcba9876543210")
	derive, err := pbkdf2.Key(sha512.New, password, salt, 100000, 32)
	if err != nil {
		t.Fatal(err)
	}
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	mpi := func(value *big.Int) []byte {
		return append(binary.BigEndian.AppendUint16(nil, uint16(value.BitLen())), value.Bytes()...)
	}
	private := append(mpi(privateKey.Primes[0]), mpi(privateKey.Primes[1])...)
	private = append(private, mpi(privateKey.D)...)
	pad := func(data []byte) []byte {
		length := (len(data) + aes.BlockSize - 1) / aes.BlockSize * aes.BlockSize
		return append(data, make([]byte, length-len(data))...)
	}
	private = pad(private)
	masterCipher, _ := aes.NewCipher(master)
	for offset := 0; offset < len(private); offset += aes.BlockSize {
		masterCipher.Encrypt(private[offset:], private[offset:])
	}
	session := bytes.Repeat([]byte{0x42}, 43)
	secret := new(big.Int).Exp(new(big.Int).SetBytes(session), big.NewInt(int64(privateKey.E)), privateKey.N)
	passwordCipher, _ := aes.NewCipher(derive[:aes.BlockSize])
	wrappedMaster := make([]byte, aes.BlockSize)
	passwordCipher.Encrypt(wrappedMaster, master)
	login, err := json.Marshal([]map[string]string{{
		"k": encode(wrappedMaster), "privk": encode(private), "csid": encode(mpi(secret)),
	}})
	if err != nil {
		t.Fatal(err)
	}
	wrappedKey := make([]byte, aes.BlockSize)
	masterCipher.Encrypt(wrappedKey, key)
	name, err := json.Marshal(map[string]string{"n": folder})
	if err != nil {
		t.Fatal(err)
	}
	attributes := pad(append([]byte("MEGA"), name...))
	folderCipher, _ := aes.NewCipher(key)
	cipher.NewCBCEncrypter(folderCipher, make([]byte, aes.BlockSize)).CryptBlocks(attributes, attributes)
	listing, err := json.Marshal([]map[string]any{{"sn": "fixture", "f": []map[string]any{
		{"h": "root1234", "t": 2},
		{"h": "item1234", "p": "root1234", "u": "fixture", "t": 1,
			"k": "fixture:" + encode(wrappedKey), "a": encode(attributes), "ts": 1700000000},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return login, encode(session), listing
}

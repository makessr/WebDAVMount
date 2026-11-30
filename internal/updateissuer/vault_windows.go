// Package updateissuer is an operator-only update publisher, never a client dependency.
package updateissuer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type PublicKey struct {
	KeyID     string `json:"keyId"`
	PublicKey string `json:"publicKey"`
}
type keyRecord struct {
	KeyID   string `json:"keyId"`
	Private []byte `json:"private"`
}

func safePath(path string) error {
	if !filepath.IsAbs(path) || filepath.VolumeName(path) == "" || strings.HasPrefix(path, `\\`) {
		return errors.New("absolute local path required")
	}
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		ptr, e := windows.UTF16PtrFromString(p)
		if e != nil {
			return errors.New("invalid path")
		}
		attr, e := windows.GetFileAttributes(ptr)
		if e == nil && attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return errors.New("reparse path refused")
		}
		if e != nil && !os.IsNotExist(e) {
			return errors.New("path unavailable")
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}
func writeNew(path string, data []byte) error {
	if e := safePath(path); e != nil {
		return e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errors.New("destination unavailable or already exists")
	}
	ok := false
	defer func() {
		if !ok {
			os.Remove(path)
		}
	}()
	_, a := f.Write(data)
	b := f.Sync()
	c := f.Close()
	if a != nil || b != nil || c != nil {
		return errors.New("file write failed")
	}
	ok = true
	return nil
}
func protect(data []byte, decrypt bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty key data")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	entropy := []byte("WebDAVMount/update-issuer-key/v1")
	extra := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&in, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&in, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, errors.New("key protection failed")
	}
	defer func() {
		clear(unsafe.Slice(out.Data, int(out.Size)))
		windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	}()
	return append([]byte(nil), unsafe.Slice(out.Data, int(out.Size))...), nil
}

// Init returns public metadata only. Private bytes exist only in memory and in
// current-user DPAPI-protected form in the new key file; it never overwrites.
func Init(path, keyID string) (PublicKey, error) {
	if _, err := validateID(keyID); err != nil {
		return PublicKey{}, errors.New("invalid key identifier")
	}
	if err := safePath(path); err != nil {
		return PublicKey{}, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return PublicKey{}, errors.New("key generation failed")
	}
	defer clear(priv)
	plain, err := json.Marshal(keyRecord{keyID, priv})
	if err != nil {
		return PublicKey{}, errors.New("key encoding failed")
	}
	defer clear(plain)
	encrypted, err := protect(plain, false)
	if err != nil {
		return PublicKey{}, err
	}
	if err = writeNew(path, encrypted); err != nil {
		return PublicKey{}, err
	}
	return PublicKey{keyID, base64.StdEncoding.EncodeToString(pub)}, nil
}

func load(path string) (keyRecord, error) {
	if err := safePath(path); err != nil {
		return keyRecord{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return keyRecord{}, errors.New("key file unavailable")
	}
	defer f.Close()
	encrypted, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(encrypted) > 65536 {
		return keyRecord{}, errors.New("invalid key file")
	}
	plain, err := protect(encrypted, true)
	if err != nil {
		return keyRecord{}, err
	}
	defer clear(plain)
	record, err := decodeKeyRecord(plain)
	if err != nil {
		return keyRecord{}, err
	}
	if _, err = validateID(record.KeyID); err != nil {
		clear(record.Private)
		return keyRecord{}, errors.New("invalid protected key")
	}
	derived := ed25519.NewKeyFromSeed(record.Private[:ed25519.SeedSize])
	defer clear(derived)
	if !bytes.Equal(derived, record.Private) {
		clear(record.Private)
		return keyRecord{}, errors.New("invalid protected key")
	}
	return record, nil
}

func decodeKeyRecord(plain []byte) (keyRecord, error) {
	d := json.NewDecoder(bytes.NewReader(plain))
	opening, err := d.Token()
	if err != nil || opening != json.Delim('{') {
		return keyRecord{}, errors.New("invalid protected key")
	}
	fields := map[string]string{}
	for d.More() {
		key, e := d.Token()
		name, ok := key.(string)
		if e != nil || !ok || (name != "keyId" && name != "private") {
			return keyRecord{}, errors.New("invalid protected key")
		}
		if _, exists := fields[name]; exists {
			return keyRecord{}, errors.New("invalid protected key")
		}
		var value string
		if e = d.Decode(&value); e != nil || value == "" {
			return keyRecord{}, errors.New("invalid protected key")
		}
		fields[name] = value
	}
	closing, err := d.Token()
	if err != nil || closing != json.Delim('}') || len(fields) != 2 {
		return keyRecord{}, errors.New("invalid protected key")
	}
	if _, err = d.Token(); err != io.EOF {
		return keyRecord{}, errors.New("invalid protected key")
	}
	private, err := base64.StdEncoding.Strict().DecodeString(fields["private"])
	if err != nil || len(private) != ed25519.PrivateKeySize || base64.StdEncoding.EncodeToString(private) != fields["private"] {
		clear(private)
		return keyRecord{}, errors.New("invalid protected key")
	}
	return keyRecord{KeyID: fields["keyId"], Private: private}, nil
}

func Public(path string) (PublicKey, error) {
	record, err := load(path)
	if err != nil {
		return PublicKey{}, err
	}
	defer clear(record.Private)
	pub := ed25519.PrivateKey(record.Private).Public().(ed25519.PublicKey)
	return PublicKey{record.KeyID, base64.StdEncoding.EncodeToString(pub)}, nil
}

func validateID(id string) ([]byte, error) {
	if !regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$").MatchString(id) {
		return nil, errors.New("invalid key identifier")
	}
	return []byte(id), nil
}

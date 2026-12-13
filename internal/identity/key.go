package identity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// KeyFileName は、データのフォルダーに置くサーバーの鍵(ECDSA P-256)のファイルの名前。
// 中身は PKCS #8 の PEM(`openssl pkey` などでも読める形)。
const KeyFileName = "identity_p256.pem"

// LegacyKeyFileName は、前の方式(Ed25519)の鍵のファイルの名前。読まず、消さない。
const LegacyKeyFileName = "identity_ed25519.pem"

// LegacyKeyExists は、dir に前の方式の鍵のファイルがあるかを返す(起動のログに出すため)。
func LegacyKeyExists(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, LegacyKeyFileName))
	return err == nil
}

// keyFileMode は、鍵のファイルの権限。持ち主だけが読み書きできる。
const keyFileMode fs.FileMode = 0o600

// LoadOrCreateKey は、dir の鍵を読む。無ければ作って権限 0600 で置く(§19.2)。
// created は、今回作ったときに true。
//
// 鍵のファイルが持ち主以外にも読める権限なら 0600 に直す。直せなければエラーにする。
// 読めない・壊れているときもエラーにし、黙って作り直さない(鍵が替わると APK の登録がすべて無効になるため)。
func LoadOrCreateKey(dir string) (key *ecdsa.PrivateKey, created bool, err error) {
	path := filepath.Join(dir, KeyFileName)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		key, err := createKey(path)
		return key, err == nil, err
	case err != nil:
		return nil, false, fmt.Errorf("identity key: %w", err)
	case !info.Mode().IsRegular():
		return nil, false, fmt.Errorf("identity key: %s is not a regular file", path)
	}

	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, keyFileMode); err != nil {
			return nil, false, fmt.Errorf("identity key: %s is readable by others and chmod failed: %w", path, err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("identity key: %w", err)
	}
	key, err = parseKey(data)
	if err != nil {
		return nil, false, fmt.Errorf("identity key %s: %w", path, err)
	}
	return key, false, nil
}

func createKey(path string) (*ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("identity key: generate: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("identity key: marshal: %w", err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	// O_EXCL で、既にあるファイルを上書きしない。
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, keyFileMode)
	if err != nil {
		return nil, fmt.Errorf("identity key: create: %w", err)
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(path)
		return nil, fmt.Errorf("identity key: write: %w", err)
	}
	// umask で権限が変わっていても 0600 にそろえる。
	if err := os.Chmod(path, keyFileMode); err != nil {
		return nil, fmt.Errorf("identity key: chmod: %w", err)
	}
	return key, nil
}

func parseKey(data []byte) (*ecdsa.PrivateKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" || len(pemTrim(rest)) != 0 {
		return nil, errors.New("not a single PKCS #8 PEM block")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("not an ECDSA P-256 key")
	}
	return key, nil
}

// pemTrim は、PEM の後ろの空白だけの残りを空にする。
func pemTrim(b []byte) []byte {
	for len(b) > 0 && (b[0] == '\n' || b[0] == '\r' || b[0] == ' ' || b[0] == '\t') {
		b = b[1:]
	}
	return b
}

// Fingerprint は、公開鍵の指紋を返す。Web の設定画面と起動のログに出す。
// pubDER は公開鍵の SubjectPublicKeyInfo の DER([PublicKeyDER])。
// 形は "SHA256:" に、DER の SHA-256 を base64(パディングなし)で続けたもの
// (OpenSSH の指紋と同じ書き方)。
func Fingerprint(pubDER []byte) string {
	sum := sha256.Sum256(pubDER)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

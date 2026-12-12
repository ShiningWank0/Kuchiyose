package identity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// テストのベクトル。APK の側で同じ中身・署名・登録の証明を作れるかを確かめるのに使う。
// 期待する値は、この実装とは別に、OpenSSL(Ed25519 の署名)と Python の hmac・struct で計算したもの。
var vector = struct {
	seed      string // Ed25519 の秘密鍵の種(32 バイト)
	origin    string
	nonce     string // クエリに書く形(base64url、パディングなし)
	nonceHex  string
	code      string
	publicKey string
	idMsg     string
	signature string
	pairMsg   string
	pairProof string
	finger    string
}{
	seed:      "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
	origin:    "https://kuchiyose.example.com",
	nonce:     "QEFCQ0RFRkdISUpLTE1OTw",
	nonceHex:  "404142434445464748494a4b4c4d4e4f",
	code:      "0123456789ABCDEFGHJK",
	publicKey: "03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8",
	idMsg: "00000015" + hex.EncodeToString([]byte("kuchiyose-identity-v1")) +
		"0000001d" + hex.EncodeToString([]byte("https://kuchiyose.example.com")) +
		"00000010" + "404142434445464748494a4b4c4d4e4f",
	signature: "1ba8da1ff0a3d874bcfafeeef834272ff759ceeafcfcc82deac9f5b6a5f03617" +
		"650826691cbd1877830123e974c9fb69ed63d8ea9cbcbc390131a6e0e664a100",
	pairMsg: "00000011" + hex.EncodeToString([]byte("kuchiyose-pair-v1")) +
		"0000001d" + hex.EncodeToString([]byte("https://kuchiyose.example.com")) +
		"00000010" + "404142434445464748494a4b4c4d4e4f" +
		"00000020" + "03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8",
	pairProof: "44cc4a41c16c88c334ffcd0def38faba1962871b4b718af6b66eba866812158d",
	finger:    "SHA256:Vkdap1RjR0wChd9dvyvKtz2mUTWIOem3dIGy6rEHcIw",
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVector(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(mustHex(t, vector.seed))
	pub := priv.Public().(ed25519.PublicKey)
	if got := hex.EncodeToString(pub); got != vector.publicKey {
		t.Fatalf("public key = %s, want %s", got, vector.publicKey)
	}

	nonce, err := ParseNonce(vector.nonce)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(nonce, mustHex(t, vector.nonceHex)) {
		t.Fatalf("nonce = %x", nonce)
	}

	if got := hex.EncodeToString(IdentityMessage(vector.origin, nonce)); got != vector.idMsg {
		t.Errorf("identity message\n got %s\nwant %s", got, vector.idMsg)
	}
	sig := Sign(priv, vector.origin, nonce)
	if got := hex.EncodeToString(sig); got != vector.signature {
		t.Errorf("signature\n got %s\nwant %s", got, vector.signature)
	}
	if !ed25519.Verify(pub, IdentityMessage(vector.origin, nonce), sig) {
		t.Error("signature does not verify")
	}

	if got := hex.EncodeToString(PairMessage(vector.origin, nonce, pub)); got != vector.pairMsg {
		t.Errorf("pair message\n got %s\nwant %s", got, vector.pairMsg)
	}
	if got := hex.EncodeToString(PairProof(vector.code, vector.origin, nonce, pub)); got != vector.pairProof {
		t.Errorf("pair proof\n got %s\nwant %s", got, vector.pairProof)
	}
	if got := Fingerprint(pub); got != vector.finger {
		t.Errorf("fingerprint = %s, want %s", got, vector.finger)
	}
}

func TestSignatureBindsOriginAndNonce(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(mustHex(t, vector.seed))
	pub := priv.Public().(ed25519.PublicKey)
	nonce := mustHex(t, vector.nonceHex)
	sig := Sign(priv, vector.origin, nonce)

	other := bytes.Clone(nonce)
	other[0] ^= 1
	if ed25519.Verify(pub, IdentityMessage("https://evil.example.com", nonce), sig) {
		t.Error("signature verified for another origin")
	}
	if ed25519.Verify(pub, IdentityMessage(vector.origin, other), sig) {
		t.Error("signature verified for another nonce")
	}
	// 用途の違う中身(登録の証明の中身)では通らない。
	if ed25519.Verify(pub, PairMessage(vector.origin, nonce, pub), sig) {
		t.Error("signature verified for the pair message")
	}

	proof := PairProof(vector.code, vector.origin, nonce, pub)
	if hmac.Equal(proof, PairProof("0123456789ABCDEFGHJM", vector.origin, nonce, pub)) {
		t.Error("proof equal for another code")
	}
	if hmac.Equal(proof, PairProof(vector.code, vector.origin, other, pub)) {
		t.Error("proof equal for another nonce")
	}
}

// 長さを前に付けるので、境目を動かした組み合わせが同じ中身にならない。
func TestMessageIsUnambiguous(t *testing.T) {
	a := IdentityMessage("https://a.example", []byte("bc"))
	b := IdentityMessage("https://a.exampleb", []byte("c"))
	if bytes.Equal(a, b) {
		t.Fatal("messages collide")
	}
}

func TestParseNonce(t *testing.T) {
	ok := []string{
		vector.nonce,
		Encoding.EncodeToString(make([]byte, MinNonceBytes)),
		Encoding.EncodeToString(bytes.Repeat([]byte{0xff}, MaxNonceBytes)),
	}
	for _, s := range ok {
		if _, err := ParseNonce(s); err != nil {
			t.Errorf("ParseNonce(%q) = %v", s, err)
		}
	}
	bad := []string{
		"",
		Encoding.EncodeToString(make([]byte, MinNonceBytes-1)),
		Encoding.EncodeToString(make([]byte, MaxNonceBytes+1)),
		strings.Repeat("A", 1000),
		vector.nonce + "==",            // パディング
		"QEFCQ0RFRkdISUpLTE1OTx",       // 余りのビットが 0 でない
		"QEFCQ0RFRkdISUpL+E1OTw",       // 標準の base64 の文字
		"QEFCQ0RFRkdISUpL/E1OTw",       // 標準の base64 の文字
		"QEFCQ0RFRkdI\nSUpLTE1OTw",     // 改行
		"QEFCQ0RFRkdI SUpLTE1OTw",      // 空白
		"QEFCQ0RFRkdISUpLTE1OTw%3D%3D", // エンコードした文字
		vector.nonce[:21],              // 長さの余りが 1 になる形
	}
	for _, s := range bad {
		if _, err := ParseNonce(s); !errors.Is(err, ErrInvalidNonce) {
			t.Errorf("ParseNonce(%q) = %v, want ErrInvalidNonce", s, err)
		}
	}
}

func TestNormalizeOrigin(t *testing.T) {
	ok := map[string]string{
		"https://kuchiyose.example.com":      "https://kuchiyose.example.com",
		"kuchiyose.example.com":              "https://kuchiyose.example.com",
		"HTTPS://Kuchiyose.Example.COM":      "https://kuchiyose.example.com",
		"https://kuchiyose.example.com.":     "https://kuchiyose.example.com",
		"https://kuchiyose.example.com/":     "https://kuchiyose.example.com",
		"  https://kuchiyose.example.com  ":  "https://kuchiyose.example.com",
		"https://kuchiyose.example.com:443":  "https://kuchiyose.example.com",
		"https://kuchiyose.example.com:8443": "https://kuchiyose.example.com:8443",
		"kuchiyose.example.com.:8443/":       "https://kuchiyose.example.com:8443",
		"https://xn--r8jz45g.example.com":    "https://xn--r8jz45g.example.com",
		"https://192.0.2.10:8443":            "https://192.0.2.10:8443",
		"https://a-b.example.com":            "https://a-b.example.com",
	}
	for in, want := range ok {
		got, err := NormalizeOrigin(in)
		if err != nil || got != want {
			t.Errorf("NormalizeOrigin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"",
		"http://kuchiyose.example.com",
		"ftp://kuchiyose.example.com",
		"https://",
		"https://kuchiyose.example.com/path",
		"https://kuchiyose.example.com//",
		"https://kuchiyose.example.com?x=1",
		"https://kuchiyose.example.com#x",
		"https://user@kuchiyose.example.com",
		"https://user:pass@kuchiyose.example.com",
		"https://kuchiyose.example.com:",
		"https://kuchiyose.example.com:0",
		"https://kuchiyose.example.com:08443",
		"https://kuchiyose.example.com:65536",
		"https://kuchiyose.example.com:abc",
		"https://[2001:db8::1]",
		"https://[2001:db8::1]:8443",
		"https://例え.example.com",
		"https://kuchiyose..example.com",
		"https://-kuchiyose.example.com",
		"https://kuchiyose-.example.com",
		"https://kuchiyose_x.example.com",
		"https://kuchiyose.example.com\\x",
		"https://kuchi yose.example.com",
		"https://" + strings.Repeat("a", 64) + ".example.com",
		"https://" + strings.Repeat("a.", 127) + "aa",
	}
	for _, in := range bad {
		if got, err := NormalizeOrigin(in); !errors.Is(err, ErrInvalidOrigin) {
			t.Errorf("NormalizeOrigin(%q) = %q, %v; want ErrInvalidOrigin", in, got, err)
		}
	}
}

func TestLoadOrCreateKey(t *testing.T) {
	dir := t.TempDir()
	key1, created, err := LoadOrCreateKey(dir)
	if err != nil || !created {
		t.Fatalf("first load: created=%v err=%v", created, err)
	}
	path := filepath.Join(dir, KeyFileName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("key file mode = %o, want 600", perm)
	}

	key2, created, err := LoadOrCreateKey(dir)
	if err != nil || created {
		t.Fatalf("second load: created=%v err=%v", created, err)
	}
	if !key1.Equal(key2) {
		t.Error("reloaded key differs")
	}

	// 他の人も読める権限なら 0600 に直す。
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateKey(dir); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(path)
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("key file mode after reload = %o, want 600", perm)
	}
}

func TestLoadOrCreateKeyRejectsBrokenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, KeyFileName)
	if err := os.WriteFile(path, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateKey(dir); err == nil {
		t.Fatal("broken key file accepted")
	}
	// 壊れたファイルを黙って作り直さない。
	data, _ := os.ReadFile(path)
	if string(data) != "not a key" {
		t.Fatal("broken key file was overwritten")
	}
}

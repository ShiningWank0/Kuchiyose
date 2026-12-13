package identity

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// テストのベクトル。APK の側で、同じ中身・登録の証明を作れるか、署名を確かめられるかを試すのに使う。
//
// 鍵は、この実装とは別に OpenSSL で作った P-256 の鍵で、テストのためだけのもの。
// 署名は OpenSSL(`openssl pkeyutl -sign -digest sha256 -rawin`)で作り、OpenSSL で確かめたもの。
// ECDSA の署名は作るたびに変わるので、この署名は「確かめると通る」1 組として使う(同じ値を作れるかは試さない)。
// 中身・登録の証明・指紋は、Python の struct・hmac・hashlib で計算したもの。
var vector = struct {
	privateKeyPEM string // PKCS #8 の PEM(テスト用の鍵)
	privateScalar string // 秘密鍵の d(32 バイト)
	publicKeyDER  string // SubjectPublicKeyInfo の DER(91 バイト)
	publicKeyB64  string // 応答の public_key(base64url、パディングなし)
	origin        string
	nonce         string // クエリに書く形(base64url、パディングなし)
	nonceHex      string
	code          string
	idMsg         string
	signature     string // ASN.1 DER(70 バイト)
	signatureB64  string // 応答の signature
	pairMsg       string
	pairProof     string
	finger        string
}{
	privateKeyPEM: `-----BEGIN PRIVATE KEY-----
MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQgyd+/sIlJpAYuj7vG
ALbWsLiq9icSlp9U5jmI/RM+BR6hRANCAARrtefRJ531p7I5Zzqq3a9oN7kiKulX
ClfN0wfLzk6LIvhO94IKW0kMvLOMOfjrXt2Ug7SdidtAW/uM4g7ft/yb
-----END PRIVATE KEY-----
`,
	privateScalar: "c9dfbfb08949a4062e8fbbc600b6d6b0b8aaf62712969f54e63988fd133e051e",
	publicKeyDER: "3059301306072a8648ce3d020106082a8648ce3d03010703420004" +
		"6bb5e7d1279df5a7b239673aaaddaf6837b9222ae9570a57cdd307cbce4e8b22" +
		"f84ef7820a5b490cbcb38c39f8eb5edd9483b49d89db405bfb8ce20edfb7fc9b",
	publicKeyB64: "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEa7Xn0Sed9aeyOWc6qt2vaDe5IirpVwpXzdMHy85OiyL4TveCCltJDLyzjDn4617dlIO0nYnbQFv7jOIO37f8mw",
	origin:       "https://kuchiyose.example.com",
	nonce:        "QEFCQ0RFRkdISUpLTE1OTw",
	nonceHex:     "404142434445464748494a4b4c4d4e4f",
	code:         "0123456789ABCDEFGHJK",
	idMsg: "00000015" + hex.EncodeToString([]byte("kuchiyose-identity-v1")) +
		"0000001d" + hex.EncodeToString([]byte("https://kuchiyose.example.com")) +
		"00000010" + "404142434445464748494a4b4c4d4e4f",
	signature: "30440220332690dafec1e4a9515dea125aefd0c064ff7a94f4089113d43cd0114dc7b851" +
		"02201540e523d73f653d12d38bedcdff7da75245d1f473f49fd9f65a9271d9eed07c",
	signatureB64: "MEQCIDMmkNr-weSpUV3qElrv0MBk_3qU9AiRE9Q80BFNx7hRAiAVQOUj1z9lPRLTi-3N_32nUkXR9HP0n9n2WpJx2e7QfA",
	pairMsg: "00000011" + hex.EncodeToString([]byte("kuchiyose-pair-v1")) +
		"0000001d" + hex.EncodeToString([]byte("https://kuchiyose.example.com")) +
		"00000010" + "404142434445464748494a4b4c4d4e4f" +
		"0000005b" + "3059301306072a8648ce3d020106082a8648ce3d03010703420004" +
		"6bb5e7d1279df5a7b239673aaaddaf6837b9222ae9570a57cdd307cbce4e8b22" +
		"f84ef7820a5b490cbcb38c39f8eb5edd9483b49d89db405bfb8ce20edfb7fc9b",
	pairProof: "635eacc0d3edc01f8eff41aa2d48507cccfcd6248bee1b980f81c09aec9924c3",
	finger:    "SHA256:kQ3R7gL3fnmS2OYFugLMiNq5pxSmlxet9h2ZQhyzFCI",
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func vectorKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := parseKey([]byte(vector.privateKeyPEM))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestVector(t *testing.T) {
	priv := vectorKey(t)
	if got := hex.EncodeToString(priv.D.FillBytes(make([]byte, 32))); got != vector.privateScalar {
		t.Fatalf("private scalar = %s", got)
	}
	pub, err := PublicKeyDER(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(pub); got != vector.publicKeyDER {
		t.Fatalf("public key DER\n got %s\nwant %s", got, vector.publicKeyDER)
	}
	if got := Encoding.EncodeToString(pub); got != vector.publicKeyB64 {
		t.Fatalf("public key base64url = %s", got)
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

	// OpenSSL で作った署名を確かめられる。
	sig := mustHex(t, vector.signature)
	if got := Encoding.EncodeToString(sig); got != vector.signatureB64 {
		t.Errorf("signature base64url = %s", got)
	}
	if !Verify(pub, vector.origin, nonce, sig) {
		t.Error("vector signature does not verify")
	}
	// この実装で作った署名も確かめられる(値は毎回変わる)。
	mine, err := Sign(priv, vector.origin, nonce)
	if err != nil {
		t.Fatal(err)
	}
	if !Verify(pub, vector.origin, nonce, mine) {
		t.Error("own signature does not verify")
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
	pub := mustHex(t, vector.publicKeyDER)
	nonce := mustHex(t, vector.nonceHex)
	sig := mustHex(t, vector.signature)

	other := bytes.Clone(nonce)
	other[0] ^= 1
	if Verify(pub, "https://evil.example.com", nonce, sig) {
		t.Error("signature verified for another origin")
	}
	if Verify(pub, vector.origin, other, sig) {
		t.Error("signature verified for another nonce")
	}
	broken := bytes.Clone(sig)
	broken[len(broken)-1] ^= 1
	if Verify(pub, vector.origin, nonce, broken) {
		t.Error("altered signature verified")
	}
	// 用途の違う中身(登録の証明の中身)への署名としては通らない。
	h := sha256.Sum256(PairMessage(vector.origin, nonce, pub))
	parsed, _ := x509.ParsePKIXPublicKey(pub)
	if ecdsa.VerifyASN1(parsed.(*ecdsa.PublicKey), h[:], sig) {
		t.Error("signature verified for the pair message")
	}
	// 別の鍵では通らない。
	otherKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	otherPub, _ := PublicKeyDER(&otherKey.PublicKey)
	if Verify(otherPub, vector.origin, nonce, sig) {
		t.Error("signature verified with another key")
	}

	proof := PairProof(vector.code, vector.origin, nonce, pub)
	if hmac.Equal(proof, PairProof("0123456789ABCDEFGHJM", vector.origin, nonce, pub)) {
		t.Error("proof equal for another code")
	}
	if hmac.Equal(proof, PairProof(vector.code, vector.origin, other, pub)) {
		t.Error("proof equal for another nonce")
	}
	if hmac.Equal(proof, PairProof(vector.code, vector.origin, nonce, otherPub)) {
		t.Error("proof equal for another public key")
	}
}

// P-256 でない公開鍵は確かめに使わない。
func TestVerifyRejectsOtherKeyTypes(t *testing.T) {
	nonce := mustHex(t, vector.nonceHex)
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	edDER, err := x509.MarshalPKIXPublicKey(edPub)
	if err != nil {
		t.Fatal(err)
	}
	edSig := ed25519.Sign(edPriv, IdentityMessage(vector.origin, nonce))
	if Verify(edDER, vector.origin, nonce, edSig) {
		t.Error("Ed25519 key accepted")
	}
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if _, err := PublicKeyDER(&p384.PublicKey); err == nil {
		t.Error("P-384 key accepted by PublicKeyDER")
	}
	if Verify([]byte("not a key"), vector.origin, nonce, mustHex(t, vector.signature)) {
		t.Error("garbage key accepted")
	}
}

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
	if !key1.Equal(key2) || key1.Curve != elliptic.P256() {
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

func TestLoadOrCreateKeyRejectsOtherKeyTypes(t *testing.T) {
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	for name, key := range map[string]any{"ed25519": edPriv, "p384": p384} {
		dir := t.TempDir()
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		if err := os.WriteFile(filepath.Join(dir, KeyFileName), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadOrCreateKey(dir); err == nil {
			t.Errorf("%s key accepted", name)
		}
	}
}

// 前の方式の鍵のファイルは読まず、消さず、新しい鍵を別の名前で作る。
func TestLegacyKeyIsIgnored(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, LegacyKeyFileName)
	if err := os.WriteFile(legacy, []byte("old key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !LegacyKeyExists(dir) {
		t.Fatal("legacy key not detected")
	}
	if _, created, err := LoadOrCreateKey(dir); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if data, err := os.ReadFile(legacy); err != nil || string(data) != "old key" {
		t.Fatalf("legacy key changed: %q %v", data, err)
	}
	if LegacyKeyExists(t.TempDir()) {
		t.Fatal("legacy key detected in an empty folder")
	}
}

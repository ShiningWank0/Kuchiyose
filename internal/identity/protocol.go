// Package identity は、APK がサーバーを確かめるための仕組み(仕様書 §19)を持つ。
//
// # 鍵
//
// サーバーの鍵は ECDSA の P-256(secp256r1)。サーバー(Go の crypto/ecdsa)も
// APK(Android の標準の SHA256withECDSA)も、標準の部品だけで作れて確かめられる。
//
// # 署名と HMAC にかける中身
//
// 署名(ECDSA P-256 と SHA-256)と登録の証明(HMAC-SHA256)には、次の形のバイト列をかける。
// 各部の前に、その部分のバイト数を 4 バイトの符号なし整数(ビッグエンディアン)で置く。
// これで、部分の境目がずれて別の組み合わせと同じ並びになることがない。
//
//	field(x)  = uint32_be(len(x)) || x
//
//	identity  = field("kuchiyose-identity-v1") || field(origin) || field(nonce)
//	pair      = field("kuchiyose-pair-v1") || field(origin) || field(nonce) || field(public_key)
//
//	signature  = ECDSA-P256-Sign(サーバーの秘密鍵, SHA-256(identity))  … ASN.1 DER(長さは決まっていない。70〜72 バイトほど)
//	pair_proof = HMAC-SHA256(key = 登録コード, message = pair)         … 32 バイト
//
// 署名は ASN.1 DER の SEQUENCE { r INTEGER, s INTEGER }(Java の SHA256withECDSA が作り・確かめる形と同じ)。
// ECDSA の署名は作るたびに変わるので、確かめる側は「同じ値になるか」ではなく、公開鍵で確かめる。
//
// 各部の中身:
//
//   - 用途の文字列: ASCII のバイト列。先頭に置き、署名を他の用途に使い回せないようにする。
//     方式を変えるときは末尾の版(v1)を上げる。
//   - origin: [NormalizeOrigin] で正規化した ASCII の文字列(例: "https://kuchiyose.example.com")。
//     サーバーは、設定した公開のオリジンを使う。リクエストの Host は使わない。
//   - nonce: クエリの nonce を base64url(パディングなし)から戻したバイト列(16〜64 バイト)。
//     文字列のままではなく、戻したバイト列をかける。
//   - public_key: 公開鍵の X.509 SubjectPublicKeyInfo の DER(P-256 なら 91 バイト)。
//     応答の public_key を base64url から戻したバイト列そのもの(Java の PublicKey.getEncoded() と同じ形)。
//   - 登録コード: 20 文字の ASCII のバイト列(区切りの "-" を除き、英字は大文字にしたもの。[CodeAlphabet] の文字だけ)。
//     APK は、打ち込まれた値から区切りと空白を除いて大文字にそろえてから使う。
//
// 応答の JSON のバイナリの値(public_key・signature・pair_proof)は、
// どれも base64url(RFC 4648 §5、パディングなし)で書く。
//
// APK の側で同じものを作り・確かめられるよう、identity_test.go に固定の鍵での値(テストのベクトル)を置く。
package identity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// AppName は、確かめの応答で返すアプリの名前。
	AppName = "kuchiyose"
	// ProtocolVersion は、確かめの仕組みの版。用途の文字列の版と合わせて上げる。
	ProtocolVersion = 1

	// PurposeIdentity は、サーバーの署名の用途の文字列。
	PurposeIdentity = "kuchiyose-identity-v1"
	// PurposePair は、登録の証明の用途の文字列。
	PurposePair = "kuchiyose-pair-v1"

	// MinNonceBytes と MaxNonceBytes は、ナンスを戻したバイト数の下限と上限。
	// 16 バイト(128 ビット)あれば、APK が作る乱数として十分に重ならない。
	MinNonceBytes = 16
	MaxNonceBytes = 64
)

// Encoding は、応答とナンスで使う base64url(パディングなし)。
var Encoding = base64.RawURLEncoding

// ErrInvalidNonce は、ナンスの長さか形が決まりに合わないときのエラー。
var ErrInvalidNonce = errors.New("invalid nonce")

// appendField は、4 バイトの長さを前に付けて b に足す。
func appendField(b, field []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(field)))
	return append(b, field...)
}

// IdentityMessage は、サーバーの署名にかける中身を作る。
func IdentityMessage(origin string, nonce []byte) []byte {
	b := make([]byte, 0, 12+len(PurposeIdentity)+len(origin)+len(nonce))
	b = appendField(b, []byte(PurposeIdentity))
	b = appendField(b, []byte(origin))
	b = appendField(b, nonce)
	return b
}

// PairMessage は、登録の証明にかける中身を作る。pubDER は公開鍵の SubjectPublicKeyInfo の DER。
func PairMessage(origin string, nonce, pubDER []byte) []byte {
	b := make([]byte, 0, 16+len(PurposePair)+len(origin)+len(nonce)+len(pubDER))
	b = appendField(b, []byte(PurposePair))
	b = appendField(b, []byte(origin))
	b = appendField(b, nonce)
	b = appendField(b, pubDER)
	return b
}

// PublicKeyDER は、公開鍵を X.509 SubjectPublicKeyInfo の DER にする。
func PublicKeyDER(pub *ecdsa.PublicKey) ([]byte, error) {
	if pub == nil || pub.Curve != elliptic.P256() {
		return nil, errors.New("not a P-256 public key")
	}
	return x509.MarshalPKIXPublicKey(pub)
}

// Sign は、origin と nonce へのサーバーの署名(ASN.1 DER)を作る。
func Sign(priv *ecdsa.PrivateKey, origin string, nonce []byte) ([]byte, error) {
	h := sha256.Sum256(IdentityMessage(origin, nonce))
	return ecdsa.SignASN1(rand.Reader, priv, h[:])
}

// Verify は、公開鍵の DER で、origin と nonce への署名を確かめる。APK が行う確かめと同じもの。
func Verify(pubDER []byte, origin string, nonce, sig []byte) bool {
	parsed, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		return false
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return false
	}
	h := sha256.Sum256(IdentityMessage(origin, nonce))
	return ecdsa.VerifyASN1(pub, h[:], sig)
}

// PairProof は、登録コードを鍵にした登録の証明を作る。code は区切りのない大文字の 20 文字。
func PairProof(code, origin string, nonce, pubDER []byte) []byte {
	mac := hmac.New(sha256.New, []byte(code))
	mac.Write(PairMessage(origin, nonce, pubDER))
	return mac.Sum(nil)
}

// ParseNonce は、クエリの nonce の値を確かめてバイト列に戻す。
// base64url(パディングなし)で、余りのビットが 0 の正しい形だけを受け付ける
// (同じバイト列を別の文字列で書けないようにするため)。
func ParseNonce(s string) ([]byte, error) {
	// 64 バイトを書くのに要るのは 86 文字。長すぎるものは戻す前に断る。
	if len(s) > Encoding.EncodedLen(MaxNonceBytes) {
		return nil, fmt.Errorf("%w: too long", ErrInvalidNonce)
	}
	b, err := Encoding.Strict().DecodeString(s)
	// 戻せても、書き直して同じ文字列にならないもの(改行を含むものなど)は断る。
	if err != nil || Encoding.EncodeToString(b) != s {
		return nil, fmt.Errorf("%w: not base64url without padding", ErrInvalidNonce)
	}
	if len(b) < MinNonceBytes || len(b) > MaxNonceBytes {
		return nil, fmt.Errorf("%w: must be %d to %d bytes", ErrInvalidNonce, MinNonceBytes, MaxNonceBytes)
	}
	return b, nil
}

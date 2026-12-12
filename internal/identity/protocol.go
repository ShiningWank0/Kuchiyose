// Package identity は、APK がサーバーを確かめるための仕組み(仕様書 §19)を持つ。
//
// # 署名と HMAC にかける中身
//
// 署名(Ed25519)と登録の証明(HMAC-SHA256)には、次の形のバイト列をかける。
// 各部の前に、その部分のバイト数を 4 バイトの符号なし整数(ビッグエンディアン)で置く。
// これで、部分の境目がずれて別の組み合わせと同じ並びになることがない。
//
//	field(x)  = uint32_be(len(x)) || x
//
//	identity  = field("kuchiyose-identity-v1") || field(origin) || field(nonce)
//	pair      = field("kuchiyose-pair-v1") || field(origin) || field(nonce) || field(public_key)
//
//	signature  = Ed25519.Sign(サーバーの秘密鍵, identity)        … 64 バイト
//	pair_proof = HMAC-SHA256(key = 登録コード, message = pair)  … 32 バイト
//
// 各部の中身:
//
//   - 用途の文字列: ASCII のバイト列。先頭に置き、署名を他の用途に使い回せないようにする。
//     方式を変えるときは末尾の版(v1)を上げる。
//   - origin: [NormalizeOrigin] で正規化した ASCII の文字列(例: "https://kuchiyose.example.com")。
//     サーバーは、設定した公開のオリジンを使う。リクエストの Host は使わない。
//   - nonce: クエリの nonce を base64url(パディングなし)から戻したバイト列(16〜64 バイト)。
//     文字列のままではなく、戻したバイト列をかける。
//   - public_key: Ed25519 の公開鍵の生の 32 バイト。
//   - 登録コード: 20 文字の ASCII のバイト列(区切りの "-" を除き、英字は大文字にしたもの。[CodeAlphabet] の文字だけ)。
//     APK は、打ち込まれた値から区切りと空白を除いて大文字にそろえてから使う。
//
// 応答の JSON のバイナリの値(public_key・signature・pair_proof)は、
// どれも base64url(RFC 4648 §5、パディングなし)で書く。
//
// APK の側で同じものを作れるよう、identity_test.go に固定の値での期待する出力(テストのベクトル)を置く。
package identity

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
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

// PairMessage は、登録の証明にかける中身を作る。
func PairMessage(origin string, nonce []byte, pub ed25519.PublicKey) []byte {
	b := make([]byte, 0, 16+len(PurposePair)+len(origin)+len(nonce)+len(pub))
	b = appendField(b, []byte(PurposePair))
	b = appendField(b, []byte(origin))
	b = appendField(b, nonce)
	b = appendField(b, pub)
	return b
}

// Sign は、origin と nonce へのサーバーの署名を作る。
func Sign(priv ed25519.PrivateKey, origin string, nonce []byte) []byte {
	return ed25519.Sign(priv, IdentityMessage(origin, nonce))
}

// PairProof は、登録コードを鍵にした登録の証明を作る。code は区切りのない大文字の 20 文字。
func PairProof(code, origin string, nonce []byte, pub ed25519.PublicKey) []byte {
	mac := hmac.New(sha256.New, []byte(code))
	mac.Write(PairMessage(origin, nonce, pub))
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

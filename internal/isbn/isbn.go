// Package isbn は、バーコードと手で打った ISBN を確かめて、保存する形(ISBN-13 の数字 13 桁)にする(仕様書 §2・§5.1)。
package isbn

import (
	"errors"
	"strings"
)

// Kind は、EAN-13 のバーコードの種類。
type Kind int

const (
	// KindInvalid は、13 桁の数字でないか、チェックディジットが合わないもの。
	KindInvalid Kind = iota
	// KindBook は、978・979 で始まる ISBN。本として受け付ける。
	KindBook
	// KindMagazine は、491 で始まる雑誌の JAN。対象外(§2)。
	KindMagazine
	// KindBookJAN は、191・192 で始まる書籍 JAN(日本の本の 2 段目のバーコード)。捨てて 1 段目を読んでもらう(§5.1)。
	KindBookJAN
	// KindOther は、本でも雑誌でもない EAN-13。
	KindOther
)

func (k Kind) String() string {
	switch k {
	case KindBook:
		return "book"
	case KindMagazine:
		return "magazine"
	case KindBookJAN:
		return "book-jan"
	case KindOther:
		return "other"
	default:
		return "invalid"
	}
}

// 入力を受け付けないわけ。画面ではこれを見て文言を選ぶ。
var (
	// ErrFormat は、桁の数や文字が ISBN の形でないこと。
	ErrFormat = errors.New("isbn: not an ISBN-10 or ISBN-13")
	// ErrChecksum は、チェックディジットが合わないこと(読み違い・打ち間違い)。
	ErrChecksum = errors.New("isbn: check digit mismatch")
	// ErrMagazine は、雑誌のバーコード(491)。「対象外です」と出す。
	ErrMagazine = errors.New("isbn: magazine (JAN 491) is not supported")
	// ErrSecondRow は、書籍 JAN の 2 段目(191・192)。「1 段目を読んでください」と出す。
	ErrSecondRow = errors.New("isbn: second-row book JAN; scan the upper barcode")
	// ErrNotBook は、本でも雑誌でもない EAN-13。
	ErrNotBook = errors.New("isbn: not a book barcode")
)

// Clean は、入力からハイフン・空白を除き、全角の数字と X を半角にする。
// 小文字の x は大文字にする。他の文字はそのまま残す(後の確かめで形の誤りになる)。
func Clean(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r == 'X':
			b.WriteRune(r)
		case r == 'x':
			b.WriteByte('X')
		case r >= '０' && r <= '９':
			b.WriteRune('0' + (r - '０'))
		case r == 'Ｘ' || r == 'ｘ':
			b.WriteByte('X')
		case isSeparator(r):
			// 除く。
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isSeparator は、ISBN の区切りとして打たれやすい文字(ハイフンの仲間と空白)。
func isSeparator(r rune) bool {
	switch r {
	case '-', ' ', '\t', '\n', '\r',
		' ', // ノーブレークスペース
		'‐', // ハイフン
		'‑', // ノーブレークハイフン
		'‒', // フィギュアダッシュ
		'–', // エンダッシュ
		'—', // エムダッシュ
		'−', // マイナス
		'ー', // 長音(日本語の入力で打たれやすい)
		'－', // 全角のハイフンマイナス
		'　': // 全角の空白
		return true
	}
	return false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ean13CheckDigit は、先頭 12 桁から EAN-13 のチェックディジットを計算する(重みは 1・3 の繰り返し)。
func ean13CheckDigit(d12 string) byte {
	sum := 0
	for i := range 12 {
		n := int(d12[i] - '0')
		if i%2 == 1 {
			n *= 3
		}
		sum += n
	}
	return byte('0' + (10-sum%10)%10)
}

// ValidEAN13 は、s が数字 13 桁で、チェックディジットが合うかを返す。
func ValidEAN13(s string) bool {
	return len(s) == 13 && allDigits(s) && ean13CheckDigit(s[:12]) == s[12]
}

// Classify は、バーコードから読んだ EAN-13 の種類を返す。s は整えずにそのまま見る。
func Classify(s string) Kind {
	if !ValidEAN13(s) {
		return KindInvalid
	}
	switch s[:3] {
	case "978", "979":
		return KindBook
	case "491":
		return KindMagazine
	case "191", "192":
		return KindBookJAN
	}
	return KindOther
}

// isbn10CheckDigit は、先頭 9 桁から ISBN-10 のチェックディジット(0〜9 または X)を計算する。
func isbn10CheckDigit(d9 string) byte {
	sum := 0
	for i := range 9 {
		sum += int(d9[i]-'0') * (10 - i)
	}
	c := (11 - sum%11) % 11
	if c == 10 {
		return 'X'
	}
	return byte('0' + c)
}

// ValidISBN10 は、s が ISBN-10(数字 9 桁と、数字か X)で、チェックディジットが合うかを返す。
func ValidISBN10(s string) bool {
	if len(s) != 10 || !allDigits(s[:9]) {
		return false
	}
	return isbn10CheckDigit(s[:9]) == s[9]
}

// ToISBN13 は、ISBN-10 を ISBN-13(978 で始まるもの)に直す。s は Clean したものを渡す。
func ToISBN13(s string) (string, error) {
	if len(s) != 10 || !allDigits(s[:9]) || !(s[9] == 'X' || (s[9] >= '0' && s[9] <= '9')) {
		return "", ErrFormat
	}
	if !ValidISBN10(s) {
		return "", ErrChecksum
	}
	d12 := "978" + s[:9]
	return d12 + string(ean13CheckDigit(d12)), nil
}

// Parse は、手で打った・バーコードで読んだ ISBN を確かめ、保存する形の ISBN-13 を返す。
// ハイフンや空白・全角の文字が入っていてもよい。ISBN-10 は ISBN-13 に直す。
// 雑誌(491)は ErrMagazine、書籍 JAN の 2 段目(191・192)は ErrSecondRow を返す。
func Parse(s string) (string, error) {
	c := Clean(s)
	switch len(c) {
	case 10:
		return ToISBN13(c)
	case 13:
		if !allDigits(c) {
			return "", ErrFormat
		}
		switch Classify(c) {
		case KindBook:
			return c, nil
		case KindMagazine:
			return "", ErrMagazine
		case KindBookJAN:
			return "", ErrSecondRow
		case KindOther:
			return "", ErrNotBook
		default:
			return "", ErrChecksum
		}
	}
	return "", ErrFormat
}

// IsJapanese は、ISBN-13 が日本の本(978-4)かを返す。情報源の問い合わせの順を決めるのに使う(§5.2)。
func IsJapanese(isbn13 string) bool {
	return len(isbn13) == 13 && strings.HasPrefix(isbn13, "9784")
}

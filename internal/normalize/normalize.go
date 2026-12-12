// Package normalize は、探す・比べるための文字の整えをする(仕様書 §11・§12・§13・§17.6)。
//
//   - Search: 探す用の形。NFKC(全角・半角をそろえる)、英字を小文字に、カタカナをひらがなに、空白を 1 つに。
//   - Key: 比べる用の形。Search のうえで、空白・記号を全部除く。
//   - SeriesKey: 版違いの比べ(§13)・抜けた巻(§12)に使うシリーズ名。Key のうえで「新装版」などの語を除く。
//   - VolumeNumber: 巻の表記から数字の巻を取り出す。
package normalize

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Search は、探す用に整えた文字を返す。タイトルの写し(books.title_norm)と、検索の語の両方に使う。
func Search(s string) string {
	s = norm.NFKC.String(s)
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(foldKana(unicode.ToLower(r)))
	}
	return b.String()
}

// foldKana は、カタカナをひらがなにする。対になるひらがなの無いもの(ヷ など)はそのまま。
//   - ァ(U+30A1)〜ヶ(U+30F6) → ぁ(U+3041)〜ゖ(U+3096)
//   - ヽ・ヾ(繰り返しの記号) → ゝ・ゞ
func foldKana(r rune) rune {
	switch {
	case r >= 'ァ' && r <= 'ヶ':
		return r - 0x60
	case r == 'ヽ' || r == 'ヾ':
		return r - 0x60
	}
	return r
}

// Key は、比べる用に整えた文字を返す。Search のうえで、空白・句読点・記号を除く。
// 著者の名前の比べ("尾田 栄一郎" と "尾田栄一郎")などに使う。
func Key(s string) string {
	return compact(Search(s))
}

func compact(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return -1
		}
		return r
	}, s)
}

// editionWords は、シリーズ名から除く版の語(§13)。長いものから順に除く(「初回限定版」を「限定版」より先に)。
// Search の形で比べるので、カタカナの語はひらがなに直してから使う(editionKeys)。
var editionWords = []string{
	"初回限定版", "新装改訂版", "改訂新版", "完全限定版",
	"新装版", "特装版", "限定版", "愛蔵版", "完全版", "豪華版", "通常版", "普及版",
	"決定版", "文庫版", "新書版", "復刻版", "合本版", "改訂版", "電子版", "ワイド版", "新版",
	"deluxe edition", "special edition", "limited edition", "new edition", "revised edition",
}

var editionKeys = func() []string {
	ks := make([]string, len(editionWords))
	for i, w := range editionWords {
		ks[i] = Search(w)
	}
	// 長いものから。
	slices.SortStableFunc(ks, func(a, b string) int {
		return utf8.RuneCountInString(b) - utf8.RuneCountInString(a)
	})
	return ks
}()

// SeriesKey は、版違いの比べ(§13)と抜けた巻(§12)に使うシリーズ名を返す(books.series_norm)。
// Search のうえで「新装版」などの語を除き、空白・記号を除く。
// 例: "ＯＮＥ ＰＩＥＣＥ（新装版）" と "one piece" は同じ "onepiece" になる。
func SeriesKey(s string) string {
	s = Search(s)
	for _, w := range editionKeys {
		s = strings.ReplaceAll(s, w, " ")
	}
	return compact(s)
}

// volumePrefixes と volumeSuffixes は、巻の番号の前後に付く語(NFKC と小文字にした形)。
var (
	volumePrefixes = []string{"volume", "vol.", "vol", "no.", "no", "第", "#", "(", "["}
	volumeSuffixes = []string{"巻", "集", "号", ")", "]"}
)

// MaxVolumeNumber は、数字の巻として扱う番号の上限。これを超える番号(情報源や手入力の誤りで
// "100000" のようになったものなど)は、数字でない巻として扱い、抜けた巻の計算(§12)に入れない。
// 実際の本で 4 桁を超える巻は無いとみなす。抜けの並びが番号に比例して大きくならないようにするため。
const MaxVolumeNumber = 9999

// VolumeNumber は、巻の表記から数字の巻を取り出す。全角の数字も読む。
// "3"・"３"・"第3巻"・"Vol.3"・"(3)" は 3。"上"・"下"・"外伝"・"3.5"・"1-2" のように、
// 番号 1 つで表せないものは数字にしない(ok が false)。漢数字("三")も数字にしない。
// MaxVolumeNumber を超える番号も数字にしない。
func VolumeNumber(volume string) (n int, ok bool) {
	s := strings.TrimSpace(strings.ToLower(norm.NFKC.String(volume)))
	for _, p := range volumePrefixes {
		if strings.HasPrefix(s, p) {
			s = strings.TrimSpace(s[len(p):])
			break
		}
	}
	for _, suf := range volumeSuffixes {
		if strings.HasSuffix(s, suf) {
			s = strings.TrimSpace(s[:len(s)-len(suf)])
			break
		}
	}
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil || v > MaxVolumeNumber {
		return 0, false
	}
	return v, true
}

// Package sources は、外の情報源(NDL サーチ・openBD・Open Library)に本の情報を問い合わせる(仕様書 §5.2・§5.3)。
//
// 問い合わせる順:
//
//	ISBN が 978-4(日本の本): NDL → openBD。項目ごとに、先の情報源で値があったものを使う。
//	それ以外の ISBN:         Open Library。
//	書名で探す:              日本語(かな・漢字)を含めば NDL、それ以外は Open Library。
//
// 表紙は、見つかった表紙の URL を結果に入れるところまで。画像を取ってきて保存するのは表紙の処理(後の PR)。
// 結果の保存(source_results)と本への書き込みは internal/books が行う。
package sources

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"kuchiyose/internal/isbn"
)

// 情報源の名前。source_results.source と book_fields.source に書く。
const (
	NDL         = "ndl"
	OpenBD      = "openbd"
	OpenLibrary = "openlibrary"
)

// Author は、著者の 1 人。
type Author struct {
	Name string
	Role string
}

// Record は、情報源から取った 1 冊の情報。分からない項目は空。
type Record struct {
	// 取った情報源。Merge で作ったものは、先に使った情報源。
	Source string
	// ISBN-13。
	ISBN         string
	Title        string
	TitleReading string
	Subtitle     string
	Series       string
	Volume       string
	EditionName  string
	Publisher    string
	// "YYYY"・"YYYY-MM"・"YYYY-MM-DD"。
	ReleaseDate string
	// BCP 47 の形("ja"・"en" など)。
	Language string
	Authors  []Author
	// 見つかった表紙の画像の URL。無ければ空。
	CoverURL string
	// 項目(books の列の名前と "authors")ごとの、値を取った情報源。Merge で埋める。
	// nil なら、全部の項目が Source から取ったもの。
	FieldSources map[string]string
}

// Fields は、Record の書誌の項目の名前(books の列の名前)。本に書くときの順。
var Fields = []string{
	"title", "title_reading", "subtitle", "series", "volume", "edition_name",
	"publisher", "release_date", "language", "authors",
}

// Value は、項目 f の値を返す(authors は空かどうかだけ分かればよいので、名前を "/" でつないだもの)。
func (r *Record) Value(f string) string {
	switch f {
	case "title":
		return r.Title
	case "title_reading":
		return r.TitleReading
	case "subtitle":
		return r.Subtitle
	case "series":
		return r.Series
	case "volume":
		return r.Volume
	case "edition_name":
		return r.EditionName
	case "publisher":
		return r.Publisher
	case "release_date":
		return r.ReleaseDate
	case "language":
		return r.Language
	case "authors":
		var names []string
		for _, a := range r.Authors {
			names = append(names, a.Name)
		}
		return strings.Join(names, "/")
	}
	panic("sources: unknown field " + f)
}

// SourceOf は、項目 f の値を取った情報源を返す。
func (r *Record) SourceOf(f string) string {
	if s, ok := r.FieldSources[f]; ok {
		return s
	}
	return r.Source
}

// Merge は、rs を前ほど優先して、項目ごとに最初に値のあったものを使う(§5.2)。
// シリーズと巻は組で取る(別の情報源のシリーズと巻を混ぜない)。nil は飛ばす。全部 nil なら nil。
func Merge(rs ...*Record) *Record {
	var out *Record
	for _, r := range rs {
		if r == nil {
			continue
		}
		if out == nil {
			out = &Record{Source: r.Source, ISBN: r.ISBN, FieldSources: map[string]string{}}
		}
		take := func(f string, dst *string, v string) {
			if *dst == "" && v != "" {
				*dst = v
				out.FieldSources[f] = r.Source
			}
		}
		take("title", &out.Title, r.Title)
		take("title_reading", &out.TitleReading, r.TitleReading)
		take("subtitle", &out.Subtitle, r.Subtitle)
		if out.Series == "" && out.Volume == "" && (r.Series != "" || r.Volume != "") {
			take("series", &out.Series, r.Series)
			take("volume", &out.Volume, r.Volume)
		}
		take("edition_name", &out.EditionName, r.EditionName)
		take("publisher", &out.Publisher, r.Publisher)
		take("release_date", &out.ReleaseDate, r.ReleaseDate)
		take("language", &out.Language, r.Language)
		if len(out.Authors) == 0 && len(r.Authors) > 0 {
			out.Authors = append([]Author(nil), r.Authors...)
			out.FieldSources["authors"] = r.Source
		}
		if out.CoverURL == "" {
			out.CoverURL = r.CoverURL
		}
		if out.ISBN == "" {
			out.ISBN = r.ISBN
		}
	}
	return out
}

// Outcome は、1 回の問い合わせの結果(source_results.outcome)。
type Outcome string

const (
	Found    Outcome = "found"
	NotFound Outcome = "not_found"
	Failed   Outcome = "error"
)

// Result は、1 つの情報源への 1 回の問い合わせの記録。internal/books が source_results に書く。
type Result struct {
	Source string
	// "isbn" か "title"。
	QueryKind string
	Query     string
	Outcome   Outcome
	// 見つかったときの情報源の応答の中身(大きさは情報源ごとの上限まで)。
	Payload     []byte
	ContentType string
	// 失敗のわけ(Outcome が Failed のとき)。
	Err error
	// 見つかった本。ISBN で引いたときは 1 冊まで。
	Records []Record
}

// ISBNLookup は、ISBN で引いた結果。
type ISBNLookup struct {
	ISBN string
	// 問い合わせた情報源ごとの記録(問い合わせた順)。
	Results []Result
	// 項目ごとに合わせた本。どこにも無ければ nil。
	Record *Record
	// 表紙の候補の URL(使う順: openBD → Open Library、§5.2)。
	CoverURLs []string
}

// Found は、どこかの情報源で見つかったかを返す。
func (l *ISBNLookup) Found() bool { return l.Record != nil }

// source は、1 つの情報源。
type source interface {
	lookupISBN(ctx context.Context, isbn13 string) Result
	searchTitle(ctx context.Context, title string) Result
}

// Options は、Client の設定。空の項目は既定の値。
type Options struct {
	// 問い合わせに付ける User-Agent。個人を特定しない、アプリの名前と版にする(§5.3)。既定は "kuchiyose"。
	UserAgent string
	// 既定は、時間切れ RequestTimeout の http.Client。
	HTTPClient *http.Client
	// 情報源の URL(テストで偽のサーバーに向けるため)。空なら本物。
	NDLURL         string
	OpenBDURL      string
	OpenLibraryURL string
	// 同じ情報源への問い合わせの間隔。0 なら既定の値(NDLInterval など)。
	NDLInterval         time.Duration
	OpenBDInterval      time.Duration
	OpenLibraryInterval time.Duration
	// 429 のときに待つ時間の最初の値。0 なら DefaultRetryWait。
	RetryWait time.Duration
}

// Client は、3 つの情報源への問い合わせをまとめる。複数のゴルーチンから使ってよい。
type Client struct {
	ndl, openbd, openlibrary source
	coverURLBase             string
}

// New は、Client を作る。
func New(o Options) *Client {
	if o.UserAgent == "" {
		o.UserAgent = "kuchiyose"
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: RequestTimeout}
	}
	if o.RetryWait == 0 {
		o.RetryWait = DefaultRetryWait
	}
	pick := func(v, def time.Duration) time.Duration {
		if v == 0 {
			return def
		}
		return v
	}
	mk := func(interval time.Duration, maxBytes int64) *fetcher {
		return &fetcher{
			client: o.HTTPClient, userAgent: o.UserAgent, maxBytes: maxBytes,
			limiter: newLimiter(interval), retryWait: o.RetryWait,
		}
	}
	ndlFetcher := mk(pick(o.NDLInterval, NDLInterval), NDLMaxBytes)
	ndlFetcher.throttled = ndlThrottled
	c := &Client{
		ndl: &ndl{base: or(o.NDLURL, ndlURL), f: ndlFetcher},
		openbd: &openBD{base: or(o.OpenBDURL, openBDURL),
			f: mk(pick(o.OpenBDInterval, OpenBDInterval), OpenBDMaxBytes)},
		openlibrary: &openLibrary{base: or(o.OpenLibraryURL, openLibraryURL),
			f: mk(pick(o.OpenLibraryInterval, OpenLibraryInterval), OpenLibraryMaxBytes)},
		coverURLBase: openLibraryCoversURL,
	}
	return c
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// ErrBadISBN は、LookupISBN に ISBN でないものを渡したこと。
var ErrBadISBN = errors.New("sources: not a book ISBN")

// LookupISBN は、ISBN で本を引く(§5.2)。情報源ごとの失敗は Results に入れ、他の情報源は続けて引く。
// 返す error は、ISBN でないものを渡したときだけ。
func (c *Client) LookupISBN(ctx context.Context, code string) (*ISBNLookup, error) {
	code, err := isbn.Parse(code)
	if err != nil {
		return nil, errors.Join(ErrBadISBN, err)
	}
	l := &ISBNLookup{ISBN: code}
	var recs []*Record
	var order []source
	if isbn.IsJapanese(code) {
		order = []source{c.ndl, c.openbd}
	} else {
		order = []source{c.openlibrary}
	}
	for _, s := range order {
		if ctx.Err() != nil {
			break
		}
		r := s.lookupISBN(ctx, code)
		l.Results = append(l.Results, r)
		if r.Outcome == Found && len(r.Records) > 0 {
			rec := r.Records[0]
			rec.ISBN = code
			recs = append(recs, &rec)
			if rec.CoverURL != "" {
				l.CoverURLs = append(l.CoverURLs, rec.CoverURL)
			}
		}
	}
	l.Record = Merge(recs...)
	l.CoverURLs = c.withFallbackCover(code, l.CoverURLs)
	if l.Record != nil {
		l.Record.CoverURL = ""
		if len(l.CoverURLs) > 0 {
			l.Record.CoverURL = l.CoverURLs[0]
		}
	}
	return l, nil
}

// withFallbackCover は、日本の本の表紙の候補の最後に、Open Library の ISBN の表紙を足す。
// 日本の本は Open Library に書誌を問い合わせないが、表紙は最後の候補にする(§5.2: openBD → Open Library)。
// ?default=false で、表紙が無ければ 404 が返る。取ってきて確かめるのは表紙の処理(internal/covers)。
func (c *Client) withFallbackCover(code string, urls []string) []string {
	if isbn.IsJapanese(code) {
		urls = append(urls, c.coverURLBase+"/b/isbn/"+code+"-L.jpg?default=false")
	}
	return urls
}

// CoverURLs は、ISBN code と、引いた結果をまとめた本 rec(保存した結果から作ったものでもよい。nil でもよい)から、
// 表紙の候補の URL を使う順に返す。LookupISBN の CoverURLs と同じ決め方。
func (c *Client) CoverURLs(code string, rec *Record) []string {
	code, err := isbn.Parse(code)
	if err != nil {
		return nil
	}
	var urls []string
	if rec != nil && rec.CoverURL != "" {
		urls = append(urls, rec.CoverURL)
	}
	urls = c.withFallbackCover(code, urls)
	// rec.CoverURL が、足した候補と同じことがある(LookupISBN の Record.CoverURL は候補の先頭)。
	return slices.Compact(urls)
}

// SearchTitle は、書名で本を探す(§5.2・§14・§16.1)。日本語を含めば NDL、それ以外は Open Library。
func (c *Client) SearchTitle(ctx context.Context, title string) Result {
	title = strings.TrimSpace(title)
	if ContainsJapanese(title) {
		return c.ndl.searchTitle(ctx, title)
	}
	return c.openlibrary.searchTitle(ctx, title)
}

// SearchNewVolumes は、新刊探し(§15)のために、NDL で書名 title の、fromYear 年以降に出た本を探す。
// 書名の言語にかかわらず NDL に問い合わせる(§15: 新刊は NDL で探す。JPRO の近刊情報が入っているため)。
func (c *Client) SearchNewVolumes(ctx context.Context, title string, fromYear int) Result {
	n, ok := c.ndl.(*ndl)
	if !ok {
		return Result{Source: NDL, QueryKind: "title", Query: title, Outcome: Failed, Err: errors.New("sources: no NDL source")}
	}
	return n.searchTitleFrom(ctx, strings.TrimSpace(title), fromYear)
}

// ContainsJapanese は、s にひらがな・カタカナ・漢字があるかを返す。
func ContainsJapanese(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
			return true
		}
	}
	return false
}

// --- 項目の整え(情報源に共通) ---

// trailingVolume は、書名の末尾の巻の番号。区切り(空白・括弧・"第…巻"・"vol")がある形だけを見る
// ("NHK2" や "1984" を巻にしない)。
//
//	"… 1"・"…　１"・"… 第1巻"・"…(1)"・"…（１）"・"…第1巻"・"… vol.1"
var trailingVolume = regexp.MustCompile(`^(.+?)(?:` +
	`[\s　]+(?:第[\s　]*)?([0-9０-９]{1,4})[\s　]*巻?` +
	`|[\s　]*[(（][\s　]*([0-9０-９]{1,4})[\s　]*[)）]` +
	`|[\s　]*第[\s　]*([0-9０-９]{1,4})[\s　]*巻` +
	`|[\s　]+(?i:vol)\.?[\s　]*([0-9０-９]{1,4}))$`)

// splitVolume は、書名の末尾から巻の番号を取り出し、(巻を除いた書名, 巻) を返す。末尾が巻でなければ ("", "")。
func splitVolume(title string) (base, volume string) {
	m := trailingVolume.FindStringSubmatch(strings.TrimSpace(title))
	if m == nil {
		return "", ""
	}
	for _, v := range m[2:] {
		if v != "" {
			return strings.TrimSpace(m[1]), v
		}
	}
	return "", ""
}

// seriesAndVolume は、書名と副書名と巻の項目から、シリーズ名と巻を決める(§5.2: シリーズ名は書名から巻を除いたもの)。
//
//   - 巻の項目が無ければ、書名の末尾の番号を巻にし、それを除いた書名をシリーズにする
//     (発売前の本は巻の項目が無く、書名の末尾に巻が入ることがある)。末尾に番号が無ければ、シリーズも巻も空。
//   - 巻の項目があれば、巻はその値。シリーズは、書名から巻を除けるときだけ書名から作る:
//     1. 書名の末尾が巻の値なら、それを除いたもの(NDL の "ノラガミ. 1"・"本の題. 上"・"… vol.03 (特集…)")。
//     2. 書名の末尾が番号の形(splitVolume)なら、それを除いたもの("… 第1巻" と巻の項目 "1" など)。
//     3. 巻が副書名に入っていれば、書名そのもの("呪術廻戦 : 劇場版 0.5 …" の "呪術廻戦")。
//     4. どれでもなければ空。書名に巻が見当たらないので、書名がシリーズ名かどうか分からない
//     (前は書名の全体をシリーズにしていて、巻の値が書名の途中にある書名などで誤っていた)。
func seriesAndVolume(title, subtitle, volume string) (series, vol string) {
	title, volume = strings.TrimSpace(title), strings.TrimSpace(volume)
	base, tail := splitVolume(title)
	if volume == "" {
		if tail == "" {
			return "", ""
		}
		return trimSeparator(base), tail
	}
	if s, ok := cutVolume(title, volume); ok {
		return s, volume
	}
	if base != "" {
		return trimSeparator(base), volume
	}
	if containsVolume(subtitle, volume) {
		return title, volume
	}
	return "", volume
}

// digitWidth は、全角の数字を半角にする(巻の値と書名の数字の書き方の違いを比べないため)。
var digitWidth = strings.NewReplacer("０", "0", "１", "1", "２", "2", "３", "3", "４", "4",
	"５", "5", "６", "6", "７", "7", "８", "8", "９", "9")

// volumeBefore は、巻の前に来てよい区切り。区切りの無い "NHK2" の "2" は巻として除かない。
const volumeBefore = " 　.．,，"

// cutVolume は、書名の末尾が巻の値 volume で、その前に区切りがあれば、巻と区切りを除いた書名を返す。
// 数字の全角・半角は区別しない(除いた後の書名は、元の書き方のまま)。
func cutVolume(title, volume string) (string, bool) {
	if !strings.HasSuffix(digitWidth.Replace(title), digitWidth.Replace(volume)) {
		return "", false
	}
	// 数字の書き換えは 1 文字を 1 文字にするので、末尾の巻は元の書名でも同じ文字数。
	rs := []rune(title)
	n := len(rs) - utf8.RuneCountInString(volume)
	if n <= 0 || !strings.ContainsRune(volumeBefore, rs[n-1]) {
		return "", false
	}
	s := trimSeparator(string(rs[:n]))
	return s, s != ""
}

// containsVolume は、s の中に巻の値 volume が、前後を数字に挟まれずに入っているかを返す。
func containsVolume(s, volume string) bool {
	s, v := digitWidth.Replace(s), digitWidth.Replace(volume)
	for i := 0; ; {
		j := strings.Index(s[i:], v)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(v)
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if !unicode.IsDigit(before) && !unicode.IsDigit(after) {
			return true
		}
		i = start + 1
	}
}

// trimSeparator は、巻を除いた後に残る、末尾の区切り(空白と、NDL の書き方 "書名. 巻" の ". ")を除く。
func trimSeparator(s string) string {
	s = strings.TrimRight(s, " 　")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "."), "．")
	return strings.TrimRight(s, " 　,，")
}

// splitSubtitle は、"書名 : 副書名" を分ける(NDL の書き方)。"Re:ゼロ" のように空白の無いコロンは分けない。
func splitSubtitle(s string) (title, subtitle string) {
	for _, sep := range []string{" : ", "　：　", " ： ", "　:　"} {
		if i := strings.Index(s, sep); i > 0 {
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+len(sep):])
		}
	}
	return strings.TrimSpace(s), ""
}

// iso639_2 は、ISO 639-2 の 3 文字の言語コードから BCP 47 への直し(よく使うものだけ)。知らないものは空にする。
var iso639_2 = map[string]string{
	"jpn": "ja", "eng": "en", "fre": "fr", "fra": "fr", "ger": "de", "deu": "de",
	"spa": "es", "ita": "it", "chi": "zh", "zho": "zh", "kor": "ko", "rus": "ru",
	"por": "pt", "dut": "nl", "nld": "nl", "lat": "la",
}

func language(code string) string {
	return iso639_2[strings.ToLower(strings.TrimSpace(code))]
}

var digitRuns = regexp.MustCompile(`[0-9]+`)

// dateFromParts は、数字の並び(年・月・日)から "YYYY"・"YYYY-MM"・"YYYY-MM-DD" を作る。
// 年が 4 桁でない・月や日が範囲の外なら、分かるところまでにする。
func dateFromParts(parts []string) string {
	if len(parts) == 0 || len(parts[0]) != 4 {
		return ""
	}
	out := parts[0]
	if len(parts) > 1 {
		m := atoi(parts[1])
		if m < 1 || m > 12 {
			return out
		}
		out += "-" + pad2(m)
		if len(parts) > 2 {
			d := atoi(parts[2])
			if d < 1 || d > 31 {
				return out
			}
			out += "-" + pad2(d)
		}
	}
	return out
}

// parseDate は、"2019.2"・"2019-02-27"・"[2019]"・"20190227"・"201902" などを §6.1 の形にする。
func parseDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 8 || len(s) == 6 {
		if digitRuns.FindString(s) == s {
			if len(s) == 8 {
				return dateFromParts([]string{s[:4], s[4:6], s[6:]})
			}
			return dateFromParts([]string{s[:4], s[4:]})
		}
	}
	return dateFromParts(digitRuns.FindAllString(s, 3))
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' || n > 1e6 {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func pad2(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// moreExact は、同じ日付を表す 2 つの書き方のうち、細かいほうを返す。
func moreExact(a, b string) string {
	if len(b) > len(a) {
		return b
	}
	return a
}

// RecordsFromPayload は、保存した応答の中身(Result.Payload)から本を読み直す。
// 保存した結果を使い、同じ ISBN を何度も問い合わせないため(§5.2)。query は問い合わせた ISBN か書名。
func RecordsFromPayload(source, kind, query string, payload []byte) ([]Record, error) {
	switch {
	case source == NDL:
		recs, err := parseNDL(payload)
		if err != nil || kind != "isbn" {
			return recs, err
		}
		return pickISBN(recs, query), nil
	case source == OpenBD && kind == "isbn":
		rec, err := parseOpenBD(payload, query)
		if rec == nil {
			return nil, err
		}
		return []Record{*rec}, nil
	case source == OpenLibrary && kind == "isbn":
		rec, err := parseOpenLibraryBook(payload, query)
		if rec == nil {
			return nil, err
		}
		return []Record{*rec}, nil
	case source == OpenLibrary && kind == "title":
		return parseOpenLibrarySearch(payload)
	}
	return nil, errors.New("sources: unknown source or query kind")
}

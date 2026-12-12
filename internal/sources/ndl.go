package sources

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"kuchiyose/internal/isbn"
)

// ndlURL は、国立国会図書館サーチの検索の API(SRU)。
const ndlURL = "https://ndlsearch.ndl.go.jp/api/sru"

// XML の名前空間。
const (
	nsSRU     = "http://www.loc.gov/zing/srw/"
	nsRDF     = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	nsDC      = "http://purl.org/dc/elements/1.1/"
	nsDCTerms = "http://purl.org/dc/terms/"
	nsDCNDL   = "http://ndl.go.jp/dcndl/terms/"
	nsFOAF    = "http://xmlns.com/foaf/0.1/"
)

// ndlISBNType は、ISBN の識別子の rdf:datatype。
const ndlISBNType = nsDCNDL + "ISBN"

type ndl struct {
	base string
	f    *fetcher
}

// sruQuery は、SRU の searchRetrieve の URL を作る。
func (n *ndl) sruQuery(cql string, max int) string {
	v := url.Values{}
	v.Set("operation", "searchRetrieve")
	v.Set("version", "1.2")
	v.Set("recordSchema", "dcndl")
	v.Set("recordPacking", "xml")
	// 所蔵の情報を除き、書誌だけにする(応答を小さくする)。
	v.Set("onlyBib", "true")
	v.Set("maximumRecords", strconv.Itoa(max))
	v.Set("query", cql)
	return n.base + "?" + v.Encode()
}

// cqlQuote は、CQL の値を "…" で囲む。中の '"' と '\' は '\' で逃がす。
func cqlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func (n *ndl) lookupISBN(ctx context.Context, code string) Result {
	// ISBN で引いても、同じ ISBN の別の書誌(所蔵館ごとの書誌など)が来ることがあるので、数件取って選ぶ。
	return n.query(ctx, "isbn", code, n.sruQuery("isbn="+cqlQuote(code), 5), code)
}

// ndlBooksOnly は、書名で探すときに付ける、資料種別を「図書」に絞る条件。
// mediatype の値は、NDL サーチの外部提供インタフェース仕様書の附録 2「データグループ ID・mediaType 一覧」の
// 表 3(資料種別)の books(図書)。これで雑誌・記事・新聞などが除かれる。出版情報登録センター(JPRO)の
// 近刊情報も「図書」に入るので、新刊探し(§15)にも付けてよい。
// それでも図書でない資料(映像資料など)が少し混ざるので、読むときにも資料の種別で除く(isBook)。
const ndlBooksOnly = ` AND mediatype="books"`

func (n *ndl) searchTitle(ctx context.Context, title string) Result {
	return n.query(ctx, "title", title, n.sruQuery("title="+cqlQuote(title)+ndlBooksOnly, SearchMaxRecords), "")
}

// searchTitleFrom は、書名で、fromYear 年以降に出た本を探す(新刊探し、§15)。
// 古い巻が上位を埋めて新しい巻が件数の上限で切れないよう、出た年で絞る。
func (n *ndl) searchTitleFrom(ctx context.Context, title string, fromYear int) Result {
	cql := "title=" + cqlQuote(title) + " AND from=" + cqlQuote(strconv.Itoa(fromYear)) + ndlBooksOnly
	return n.query(ctx, "title", title, n.sruQuery(cql, SearchMaxRecords), "")
}

func (n *ndl) query(ctx context.Context, kind, q, u, wantISBN string) Result {
	r := Result{Source: NDL, QueryKind: kind, Query: q}
	body, ct, err := n.f.get(ctx, u, "application/xml")
	if err != nil {
		r.Outcome, r.Err = Failed, err
		return r
	}
	recs, err := parseNDL(body)
	if err != nil {
		r.Outcome, r.Err = Failed, err
		return r
	}
	if wantISBN != "" {
		recs = pickISBN(recs, wantISBN)
	}
	if len(recs) == 0 {
		r.Outcome = NotFound
		return r
	}
	r.Outcome, r.Records, r.Payload, r.ContentType = Found, recs, body, ct
	return r
}

// pickISBN は、ISBN が want の本を 1 冊だけ返す。どれも ISBN が合わなければ何も返さない。
func pickISBN(recs []Record, want string) []Record {
	for _, rec := range recs {
		if rec.ISBN == want {
			return []Record{rec}
		}
	}
	return nil
}

// --- SRU の応答 ---

type sruResponse struct {
	XMLName     xml.Name       `xml:"http://www.loc.gov/zing/srw/ searchRetrieveResponse"`
	Records     sruRecords     `xml:"http://www.loc.gov/zing/srw/ records"`
	Diagnostics sruDiagnostics `xml:"http://www.loc.gov/zing/srw/ diagnostics"`
}

// 名前空間つきの "a>b" の形は、最後の要素の名前空間しか比べないので、包む型で 1 段ずつ読む。
type sruRecords struct {
	Records []sruRecord `xml:"http://www.loc.gov/zing/srw/ record"`
}

type sruDiagnostics struct {
	Diagnostics []sruDiagnostic `xml:"diagnostic"`
}

type sruDiagnostic struct {
	URI     string `xml:"uri"`
	Message string `xml:"message"`
}

type sruRecord struct {
	Data sruRecordData `xml:"http://www.loc.gov/zing/srw/ recordData"`
}

// sruRecordData は、recordData の中身。recordPacking=xml なら要素のまま、string なら逃がした文字で来る。
type sruRecordData struct {
	Inner string `xml:",innerxml"`
	Text  string `xml:",chardata"`
}

// rdfDoc は、dcndl の rdf:RDF。
type rdfDoc struct {
	Bibs []dcndlBib `xml:"http://ndl.go.jp/dcndl/terms/ BibResource"`
}

type rdfValue struct {
	Value         string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# value"`
	Transcription string `xml:"http://ndl.go.jp/dcndl/terms/ transcription"`
}

// rdfDescribed は、rdf:Description で包まれた値。包まれずに直に入っていることもある。
type rdfDescribed struct {
	Desc rdfValue `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# Description"`
	rdfValue
}

func (d rdfDescribed) value() string {
	if v := strings.TrimSpace(d.Desc.Value); v != "" {
		return v
	}
	return strings.TrimSpace(d.Value)
}

func (d rdfDescribed) transcription() string {
	if v := strings.TrimSpace(d.Desc.Transcription); v != "" {
		return v
	}
	return strings.TrimSpace(d.Transcription)
}

type typedLiteral struct {
	Type  string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# datatype,attr"`
	Value string `xml:",chardata"`
}

type agentRef struct {
	Agent foafAgent `xml:"http://xmlns.com/foaf/0.1/ Agent"`
}

type foafAgent struct {
	Name        string `xml:"http://xmlns.com/foaf/0.1/ name"`
	Description string `xml:"http://purl.org/dc/terms/ description"`
}

type resourceRef struct {
	Resource string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# resource,attr"`
}

type dcndlBib struct {
	Identifiers []typedLiteral `xml:"http://purl.org/dc/terms/ identifier"`
	// ISBN は rdfs:seeAlso の "…/isbn/<ISBN>" にも入る。dcterms:identifier が無いときに使う。
	SeeAlso []resourceRef `xml:"http://www.w3.org/2000/01/rdf-schema# seeAlso"`
	// dcterms:title(文字のまま)と dc:title(値と読み)。
	TitleLiteral []string       `xml:"http://purl.org/dc/terms/ title"`
	Titles       []rdfDescribed `xml:"http://purl.org/dc/elements/1.1/ title"`
	Volumes      []rdfDescribed `xml:"http://ndl.go.jp/dcndl/terms/ volume"`
	Edition      []string       `xml:"http://ndl.go.jp/dcndl/terms/ edition"`
	Creators     []agentRef     `xml:"http://purl.org/dc/terms/ creator"`
	DCCreators   []string       `xml:"http://purl.org/dc/elements/1.1/ creator"`
	Publishers   []agentRef     `xml:"http://purl.org/dc/terms/ publisher"`
	Dates        []string       `xml:"http://purl.org/dc/terms/ date"`
	Issued       []typedLiteral `xml:"http://purl.org/dc/terms/ issued"`
	Languages    []typedLiteral `xml:"http://purl.org/dc/terms/ language"`
	// 資料の種別(rdf:resource が "http://ndl.go.jp/ndltype/Book" など)。1 つの書誌に複数あることがある
	// (楽譜の本は Book と MusicScore、映像資料は dcmitype の MovingImage と ndltype の Blu-rayDisc など)。
	MaterialTypes []resourceRef `xml:"http://ndl.go.jp/dcndl/terms/ materialType"`
	// dcndl:seriesTitle はレーベル(「〇〇文庫」など)なので読まない(§5.2)。
}

// parseNDL は、SRU の応答から本を読む。件数が 0 のとき(「Record does not exist」の診断を含む)は空を返す。
func parseNDL(body []byte) ([]Record, error) {
	var resp sruResponse
	if err := xml.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("ndl: %w", err)
	}
	for _, d := range resp.Diagnostics.Diagnostics {
		// 1/1 は件数 0 でも返る。他の診断(問い合わせの誤りなど)は失敗にする。
		if !strings.Contains(d.Message, "does not exist") {
			return nil, fmt.Errorf("ndl: diagnostic %s: %s", d.URI, d.Message)
		}
	}
	var out []Record
	for _, rec := range resp.Records.Records {
		inner := strings.TrimSpace(rec.Data.Inner)
		if !strings.HasPrefix(inner, "<") {
			inner = strings.TrimSpace(rec.Data.Text) // recordPacking=string
		}
		var doc rdfDoc
		dec := xml.NewDecoder(bytes.NewReader([]byte(inner)))
		if err := dec.Decode(&doc); err != nil {
			return nil, fmt.Errorf("ndl: record: %w", err)
		}
		for _, b := range doc.Bibs {
			if r, ok := b.record(); ok {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// ndlBookType は、資料の種別「図書」。
const ndlBookType = "http://ndl.go.jp/ndltype/Book"

// isBook は、書誌が図書かを返す。資料の種別があって、その中に「図書」が無ければ図書でない
// (雑誌の記事・映像資料・録音資料など)。種別が 1 つも無い書誌は、分からないので図書として残す。
func (b dcndlBib) isBook() bool {
	if len(b.MaterialTypes) == 0 {
		return true
	}
	for _, m := range b.MaterialTypes {
		if strings.TrimSpace(m.Resource) == ndlBookType {
			return true
		}
	}
	return false
}

func (b dcndlBib) record() (Record, bool) {
	r := Record{Source: NDL}
	if !b.isBook() {
		return r, false
	}
	for _, id := range b.Identifiers {
		if id.Type == ndlISBNType {
			if code, err := isbn.Parse(id.Value); err == nil {
				r.ISBN = code
				break
			}
		}
	}
	for _, sa := range b.SeeAlso {
		if r.ISBN != "" {
			break
		}
		if i := strings.LastIndex(sa.Resource, "/isbn/"); i >= 0 {
			if code, err := isbn.Parse(sa.Resource[i+len("/isbn/"):]); err == nil {
				r.ISBN = code
			}
		}
	}

	full := first(b.TitleLiteral)
	reading := ""
	if len(b.Titles) > 0 {
		if full == "" {
			full = b.Titles[0].value()
		}
		reading = b.Titles[0].transcription()
	}
	if full == "" {
		return r, false
	}
	r.Title, r.Subtitle = splitSubtitle(full)
	r.TitleReading, _ = splitSubtitle(reading)
	r.TitleReading = strings.TrimSpace(strings.ReplaceAll(r.TitleReading, "　", " "))

	volume := ""
	if len(b.Volumes) > 0 {
		volume = b.Volumes[0].value()
	}
	r.Series, r.Volume = seriesAndVolume(r.Title, r.Subtitle, volume)
	r.EditionName = first(b.Edition)

	r.Authors = ndlAuthors(b)
	for _, p := range b.Publishers {
		// 頒布・発売などの説明の付いたもの(取次・発売元)より、説明の無い出版者を先に取る。
		if name := strings.TrimSpace(p.Agent.Name); name != "" && strings.TrimSpace(p.Agent.Description) == "" {
			r.Publisher = name
			break
		}
	}
	if r.Publisher == "" && len(b.Publishers) > 0 {
		r.Publisher = strings.TrimSpace(b.Publishers[0].Agent.Name)
	}

	r.ReleaseDate = parseDate(first(b.Dates))
	for _, is := range b.Issued {
		r.ReleaseDate = moreExact(r.ReleaseDate, parseDate(is.Value))
	}
	for _, l := range b.Languages {
		if lang := language(l.Value); lang != "" {
			r.Language = lang
			break
		}
	}
	return r, true
}

// roleWords は、dc:creator の末尾に付く役割の語。これに当たるときだけ、名前と役割に分ける。
var roleWords = map[string]bool{
	"著": true, "作": true, "画": true, "絵": true, "文": true, "訳": true, "編": true, "撮影": true,
	"原作": true, "漫画": true, "まんが": true, "マンガ": true, "作画": true, "原案": true, "監修": true,
	"編著": true, "共著": true, "著者": true, "翻訳": true, "イラスト": true, "写真": true, "解説": true,
	"キャラクター原案": true, "キャラクターデザイン": true, "構成": true, "脚本": true, "編集": true,
	"監訳": true, "作・絵": true, "文・絵": true, "作絵": true, "原著": true, "演奏": true,
}

// splitRole は、"はまじあき 著"・"結束バンド／演奏" を名前と役割に分ける。役割が分からなければ役割は空。
func splitRole(s string) (name, role string) {
	s = strings.TrimSpace(s)
	for _, sep := range []string{"／", "/"} {
		if i := strings.LastIndex(s, sep); i > 0 {
			if r := strings.TrimSpace(s[i+len(sep):]); roleWords[r] {
				return strings.TrimSpace(s[:i]), r
			}
		}
	}
	if i := strings.LastIndexAny(s, " 　"); i > 0 {
		r := strings.TrimSpace(s[i:])
		if roleWords[r] {
			return strings.TrimSpace(s[:i]), r
		}
	}
	return s, ""
}

// ndlAuthors は、著者の並びを作る。本に書いてある形の dc:creator を先に使い、
// 無ければ典拠の形の foaf:name("姓, 名")を使う。
func ndlAuthors(b dcndlBib) []Author {
	var out []Author
	for _, c := range b.DCCreators {
		for _, part := range strings.FieldsFunc(c, func(r rune) bool { return r == ';' || r == '；' }) {
			if name, role := splitRole(part); name != "" {
				out = append(out, Author{Name: name, Role: role})
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, c := range b.Creators {
		name := strings.TrimSpace(c.Agent.Name)
		if name == "" {
			continue
		}
		// 日本語の名前の典拠形 "土佐, 有明" は "土佐有明" にする。英字の名前("Dahl, Roald")はそのまま。
		if ContainsJapanese(name) {
			name = strings.ReplaceAll(strings.ReplaceAll(name, ", ", ""), ",", "")
		}
		out = append(out, Author{Name: name})
	}
	return out
}

// first は、空でない最初の値を返す。
func first(vs []string) string {
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

package sources

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// テストの ISBN は、チェックディジットだけ合わせた番号(実在の本とは限らない)。
// 書名・著者名は仕様書の例にある公開の書誌を手で書いたもの。
const (
	isbnBocchi1 = "9784832270015"
	isbnBocchi2 = "9784832270022"
	isbnHaruhi  = "9784044290016"
	isbnEnglish = "9780140000016"
)

const rdfHead = `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:rdfs="http://www.w3.org/2000/01/rdf-schema#" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:dcndl="http://ndl.go.jp/dcndl/terms/" xmlns:foaf="http://xmlns.com/foaf/0.1/">`

// ndlBib は、dcndl:BibResource を 1 つ書く。
func ndlBib(isbn13, title, reading, volume, extra string) string {
	vol := ""
	if volume != "" {
		vol = `<dcndl:volume><rdf:Description><rdf:value>` + volume + `</rdf:value></rdf:Description></dcndl:volume>`
	}
	return `<dcndl:BibResource rdf:about="https://example.com/bib#material">
  <dcterms:identifier rdf:datatype="http://ndl.go.jp/dcndl/terms/JPNO">00000000</dcterms:identifier>
  <dcterms:identifier rdf:datatype="http://ndl.go.jp/dcndl/terms/ISBN">` + isbn13[:3] + "-" + isbn13[3:4] + "-" + isbn13[4:] + `</dcterms:identifier>
  <dcterms:title>` + title + `</dcterms:title>
  <dc:title><rdf:Description><rdf:value>` + title + `</rdf:value><dcndl:transcription>` + reading + `</dcndl:transcription></rdf:Description></dc:title>
  ` + vol + `
  <dcndl:seriesTitle><rdf:Description><rdf:value>まんがタイムKRコミックス</rdf:value></rdf:Description></dcndl:seriesTitle>
  ` + extra + `
</dcndl:BibResource>`
}

// sru は、SRU の応答を書く。records は recordData の中身(rdf:RDF の中の要素)。
func sru(records ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<searchRetrieveResponse xmlns="http://www.loc.gov/zing/srw/"><version>1.2</version><numberOfRecords>%d</numberOfRecords><records>`, len(records))
	for _, r := range records {
		b.WriteString(`<record><recordSchema>info:srw/schema/1/dc-v1.1</recordSchema><recordPacking>xml</recordPacking><recordData>` +
			rdfHead + r + `</rdf:RDF></recordData></record>`)
	}
	b.WriteString(`</records></searchRetrieveResponse>`)
	return b.String()
}

const sruNotFound = `<searchRetrieveResponse xmlns="http://www.loc.gov/zing/srw/"><diagnostics><diagnostic xmlns="http://www.loc.gov/zing/srw/diagnostic/"><uri>info:srw/diagnostic/1/1</uri><details>An error occurred</details><message>Record does not exist</message></diagnostic></diagnostics></searchRetrieveResponse>`

const bocchiExtra = `<dcterms:creator><foaf:Agent><foaf:name>はまじ, あき</foaf:name></foaf:Agent></dcterms:creator>
  <dc:creator>はまじあき 著</dc:creator>
  <dcterms:publisher><foaf:Agent><foaf:name>芳文社</foaf:name></foaf:Agent></dcterms:publisher>
  <dcterms:date>2019.2</dcterms:date>
  <dcterms:issued rdf:datatype="http://purl.org/dc/terms/W3CDTF">2019</dcterms:issued>
  <dcterms:language rdf:datatype="http://purl.org/dc/terms/ISO639-2">jpn</dcterms:language>`

func TestParseNDL(t *testing.T) {
	body := sru(
		ndlBib(isbnBocchi2, "ぼっち・ざ・ろっく! 2", "ボッチ ザ ロック 2", "", ""),
		ndlBib(isbnBocchi1, "ぼっち・ざ・ろっく!. 1", "ボッチ ザ ロック. 1", "1", bocchiExtra),
	)
	recs, err := parseNDL([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("records = %d", len(recs))
	}
	got := pickISBN(recs, isbnBocchi1)
	if len(got) != 1 {
		t.Fatalf("pick = %v", got)
	}
	want := Record{
		Source: NDL, ISBN: isbnBocchi1, Title: "ぼっち・ざ・ろっく!. 1", TitleReading: "ボッチ ザ ロック. 1",
		Series: "ぼっち・ざ・ろっく!", Volume: "1", Publisher: "芳文社", ReleaseDate: "2019-02", Language: "ja",
		Authors: []Author{{Name: "はまじあき", Role: "著"}},
	}
	if !equalRecord(got[0], want) {
		t.Errorf("record = %+v\nwant     %+v", got[0], want)
	}
	// 巻の項目の無い本(発売前)は、書名の末尾の番号を巻にする。シリーズの項目(レーベル)は使わない。
	r2 := recs[0]
	if r2.Series != "ぼっち・ざ・ろっく!" || r2.Volume != "2" || r2.Title != "ぼっち・ざ・ろっく! 2" {
		t.Errorf("pre-release record = %+v", r2)
	}

	// 件数 0 の診断は「無い」。他の診断は失敗。
	if recs, err := parseNDL([]byte(sruNotFound)); err != nil || len(recs) != 0 {
		t.Errorf("not found: %v, %v", recs, err)
	}
	bad := strings.Replace(sruNotFound, "Record does not exist", "Query syntax error", 1)
	if _, err := parseNDL([]byte(bad)); err == nil {
		t.Error("query error diagnostic: no error")
	}
	// ISBN が rdfs:seeAlso にしか無い書誌。
	seeAlso := strings.Replace(ndlBib(isbnBocchi1, "ぼっち・ざ・ろっく!", "", "1", ""),
		`<dcterms:identifier rdf:datatype="http://ndl.go.jp/dcndl/terms/ISBN">978-4-832270015</dcterms:identifier>`,
		`<rdfs:seeAlso rdf:resource="http://iss.ndl.go.jp/isbn/`+isbnBocchi1+`"/>`, 1)
	if !strings.Contains(seeAlso, "seeAlso") {
		t.Fatal("test sample not rewritten")
	}
	if recs, err := parseNDL([]byte(sru(seeAlso))); err != nil || len(pickISBN(recs, isbnBocchi1)) != 1 {
		t.Errorf("seeAlso ISBN: %+v, %v", recs, err)
	}
	if _, err := parseNDL([]byte("<html>")); err == nil {
		t.Error("broken XML: no error")
	}

	// recordPacking=string(中身を逃がした文字)でも読める。
	inner := rdfHead + ndlBib(isbnHaruhi, "涼宮ハルヒの憂鬱", "スズミヤ ハルヒ ノ ユウウツ", "", `<dc:creator>谷川流 著</dc:creator>`) + `</rdf:RDF>`
	str := `<searchRetrieveResponse xmlns="http://www.loc.gov/zing/srw/"><records><record><recordPacking>string</recordPacking><recordData>` +
		html.EscapeString(inner) + `</recordData></record></records></searchRetrieveResponse>`
	recs, err = parseNDL([]byte(str))
	if err != nil || len(recs) != 1 || recs[0].Title != "涼宮ハルヒの憂鬱" || recs[0].Series != "" || recs[0].Volume != "" {
		t.Errorf("string packing: %+v, %v", recs, err)
	}
}

func TestNDLSubtitleAndAuthors(t *testing.T) {
	extra := `<dcterms:creator><foaf:Agent><foaf:name>土佐, 有明</foaf:name></foaf:Agent></dcterms:creator>
<dcterms:publisher><foaf:Agent><foaf:name>取次の会社</foaf:name><dcterms:description>頒布</dcterms:description></foaf:Agent></dcterms:publisher>
<dcterms:publisher><foaf:Agent><foaf:name>出版の会社</foaf:name></foaf:Agent></dcterms:publisher>
<dcndl:edition>新装版</dcndl:edition>
<dcterms:issued rdf:datatype="http://purl.org/dc/terms/W3CDTF">2025-03-14</dcterms:issued>
<dcterms:date>2025.3</dcterms:date>`
	recs, err := parseNDL([]byte(sru(ndlBib(isbnHaruhi, "本の題 : 副題の部分", "ホン ノ ダイ : フクダイ ノ ブブン", "", extra))))
	if err != nil || len(recs) != 1 {
		t.Fatalf("%v, %v", recs, err)
	}
	r := recs[0]
	if r.Title != "本の題" || r.Subtitle != "副題の部分" || r.TitleReading != "ホン ノ ダイ" {
		t.Errorf("title = %q / %q / %q", r.Title, r.Subtitle, r.TitleReading)
	}
	if !slices.Equal(r.Authors, []Author{{Name: "土佐有明"}}) {
		t.Errorf("authors = %v", r.Authors)
	}
	if r.Publisher != "出版の会社" || r.EditionName != "新装版" || r.ReleaseDate != "2025-03-14" {
		t.Errorf("record = %+v", r)
	}
}

func TestOpenBD(t *testing.T) {
	if rec, err := parseOpenBD([]byte(`[null]`), isbnHaruhi); rec != nil || err != nil {
		t.Errorf("not found: %v, %v", rec, err)
	}
	if _, err := parseOpenBD([]byte(`{`), isbnHaruhi); err == nil {
		t.Error("broken JSON: no error")
	}

	onix := `[{"onix":{"DescriptiveDetail":{
  "TitleDetail":{"TitleType":"01","TitleElement":{"TitleElementLevel":"01","TitleText":{"collationkey":"スズミヤハルヒノユウウツ","content":"涼宮ハルヒの憂鬱"}}},
  "Contributor":[{"PersonName":{"content":"谷川 流","collationkey":"タニガワ ナガル"},"ContributorRole":["A01"]},
                 {"PersonName":{"content":"いとう のいぢ"},"ContributorRole":["A12"]}],
  "Language":[{"LanguageCode":"jpn","LanguageRole":"01"}]}},
 "summary":{"isbn":"` + isbnHaruhi + `","title":"涼宮ハルヒの憂鬱","volume":"123","series":"レーベルの名前","publisher":"角川書店","pubdate":"20030610","cover":"https://cover.example.com/x.jpg","author":"谷川流／著"}}]`
	rec, err := parseOpenBD([]byte(onix), isbnHaruhi)
	if err != nil || rec == nil {
		t.Fatalf("%v, %v", rec, err)
	}
	want := Record{Source: OpenBD, ISBN: isbnHaruhi, Title: "涼宮ハルヒの憂鬱", TitleReading: "スズミヤハルヒノユウウツ",
		Publisher: "角川書店", ReleaseDate: "2003-06-10", Language: "ja", CoverURL: "https://cover.example.com/x.jpg",
		Authors: []Author{{Name: "谷川 流", Role: "著"}, {Name: "いとう のいぢ", Role: "画"}}}
	if !equalRecord(*rec, want) {
		t.Errorf("record = %+v\nwant     %+v", *rec, want)
	}

	// ONIX が無ければ summary を使う。summary.volume・summary.series は使わない。
	summary := `[{"summary":{"isbn":"` + isbnBocchi1 + `","title":"ぼっち・ざ・ろっく! 1","volume":"9","series":"レーベル","publisher":"芳文社","pubdate":"2019-02","cover":"","author":"はまじあき／著 別の人／イラスト"}}]`
	rec, err = parseOpenBD([]byte(summary), isbnBocchi1)
	if err != nil || rec == nil {
		t.Fatalf("%v, %v", rec, err)
	}
	if rec.Series != "ぼっち・ざ・ろっく!" || rec.Volume != "1" || rec.ReleaseDate != "2019-02" ||
		!slices.Equal(rec.Authors, []Author{{Name: "はまじあき", Role: "著"}, {Name: "別の人", Role: "イラスト"}}) {
		t.Errorf("summary record = %+v", rec)
	}
}

func TestOpenLibrary(t *testing.T) {
	if rec, err := parseOpenLibraryBook([]byte(`{}`), isbnEnglish); rec != nil || err != nil {
		t.Errorf("not found: %v, %v", rec, err)
	}
	body := `{"ISBN:` + isbnEnglish + `":{"title":"An Example Book","subtitle":"A Story","publish_date":"October 1, 1988",
  "authors":[{"name":"Alice Example","url":"https://openlibrary.org/authors/OL1A"}],"publishers":[{"name":"Example Press"}],
  "cover":{"small":"https://covers.example.com/1-S.jpg","large":"https://covers.example.com/1-L.jpg"}}}`
	rec, err := parseOpenLibraryBook([]byte(body), isbnEnglish)
	if err != nil || rec == nil {
		t.Fatalf("%v, %v", rec, err)
	}
	want := Record{Source: OpenLibrary, ISBN: isbnEnglish, Title: "An Example Book", Subtitle: "A Story",
		ReleaseDate: "1988-10-01", Publisher: "Example Press", CoverURL: "https://covers.example.com/1-L.jpg",
		Authors: []Author{{Name: "Alice Example"}}}
	if !equalRecord(*rec, want) {
		t.Errorf("record = %+v\nwant     %+v", *rec, want)
	}

	search := `{"numFound":2,"docs":[
  {"title":"An Example Book","author_name":["Alice Example"],"isbn":["0140000010","9791000000008","` + isbnEnglish + `"],"publisher":["Example Press"],"language":["eng"],"cover_i":42,"first_publish_year":1970},
  {"title":"","author_name":["No Title"]},
  {"title":"Another Book Vol. 3","language":["eng","fre"]}]}`
	recs, err := parseOpenLibrarySearch([]byte(search))
	if err != nil || len(recs) != 2 {
		t.Fatalf("%v, %v", recs, err)
	}
	if recs[0].ISBN != "9791000000008" || recs[0].Language != "en" || recs[0].ReleaseDate != "1970" ||
		recs[0].CoverURL != "https://covers.openlibrary.org/b/id/42-L.jpg" {
		t.Errorf("search[0] = %+v", recs[0])
	}
	if recs[1].Series != "Another Book" || recs[1].Volume != "3" || recs[1].Language != "" {
		t.Errorf("search[1] = %+v", recs[1])
	}
}

func equalRecord(a, b Record) bool {
	return a.Source == b.Source && a.ISBN == b.ISBN && a.Title == b.Title && a.TitleReading == b.TitleReading &&
		a.Subtitle == b.Subtitle && a.Series == b.Series && a.Volume == b.Volume && a.EditionName == b.EditionName &&
		a.Publisher == b.Publisher && a.ReleaseDate == b.ReleaseDate && a.Language == b.Language &&
		a.CoverURL == b.CoverURL && slices.Equal(a.Authors, b.Authors)
}

func TestHelpers(t *testing.T) {
	for _, tc := range []struct{ in, base, vol string }{
		{"ぼっち・ざ・ろっく! 1", "ぼっち・ざ・ろっく!", "1"},
		{"ぼっち・ざ・ろっく!　１", "ぼっち・ざ・ろっく!", "１"},
		{"本の題(3)", "本の題", "3"},
		{"本の題（３）", "本の題", "３"},
		{"本の題 第12巻", "本の題", "12"},
		{"本の題第2巻", "本の題", "2"},
		{"Some Title Vol. 4", "Some Title", "4"},
		{"Some Title vol4", "Some Title", "4"},
		{"NHK2", "", ""},
		{"1984", "", ""},
		{"本の題", "", ""},
		{"本の題 上", "", ""},
	} {
		base, vol := splitVolume(tc.in)
		if base != tc.base || vol != tc.vol {
			t.Errorf("splitVolume(%q) = %q, %q; want %q, %q", tc.in, base, vol, tc.base, tc.vol)
		}
	}

	for _, tc := range []struct{ title, subtitle, volume, series, vol string }{
		// 巻の項目が無い(発売前の本など): 書名の末尾の番号。
		{"ぼっち・ざ・ろっく! 3", "", "", "ぼっち・ざ・ろっく!", "3"},
		{"本の題(024)", "", "", "本の題", "024"},
		{"本の題. 2", "", "", "本の題", "2"},
		{"涼宮ハルヒの憂鬱", "", "", "", ""},
		// 巻の項目がある: 書名の末尾の巻を除く(NDL は "書名. 巻" と書く)。
		{"ぼっち・ざ・ろっく!. 1", "", "1", "ぼっち・ざ・ろっく!", "1"},
		{"ぼっち・ざ・ろっく! 1", "", "1", "ぼっち・ざ・ろっく!", "1"},
		{"本の題. 上", "", "上", "本の題", "上"},
		{"本の題 １", "", "1", "本の題", "1"},
		{"ＮＨＫの本 2", "", "2", "ＮＨＫの本", "2"},
		{"雑誌の名前. vol.03 (特集の名前/別の特集)", "", "vol.03 (特集の名前/別の特集)", "雑誌の名前", "vol.03 (特集の名前/別の特集)"},
		{"本の題 第1巻", "", "1", "本の題", "1"},
		// 巻が副書名に入っている: 書名がシリーズ名。
		{"本の題", "劇場版 0.5 副題", "0.5", "本の題", "0.5"},
		// 書名に巻が見当たらない: シリーズは空(書名の全体をシリーズにしない)。
		{"ぼっち・ざ・ろっく!", "", "1", "", "1"},
		{"本の題", "", "上", "", "上"},
		{"NHK2", "", "2", "", "2"},
		{"本の題", "第10話", "1", "", "1"},
		{"上", "", "上", "", "上"},
	} {
		s, v := seriesAndVolume(tc.title, tc.subtitle, tc.volume)
		if s != tc.series || v != tc.vol {
			t.Errorf("seriesAndVolume(%q, %q, %q) = %q, %q; want %q, %q", tc.title, tc.subtitle, tc.volume, s, v, tc.series, tc.vol)
		}
	}

	for _, tc := range []struct{ in, title, sub string }{
		{"本 : 副", "本", "副"},
		{"本　：　副", "本", "副"},
		{"Re:ゼロ", "Re:ゼロ", ""},
	} {
		if a, b := splitSubtitle(tc.in); a != tc.title || b != tc.sub {
			t.Errorf("splitSubtitle(%q) = %q, %q", tc.in, a, b)
		}
	}

	for _, tc := range []struct{ in, want string }{
		{"2019.2", "2019-02"}, {"2019.12.3", "2019-12-03"}, {"[2019]", "2019"}, {"2019-02-27", "2019-02-27"},
		{"20190227", "2019-02-27"}, {"201902", "2019-02"}, {"2019.13", "2019"}, {"19", ""}, {"", ""},
	} {
		if got := parseDate(tc.in); got != tc.want {
			t.Errorf("parseDate(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"October 1, 1988", "1988-10-01"}, {"Oct 1, 1988", "1988-10-01"}, {"October 1988", "1988-10"},
		{"1988", "1988"}, {"c1988", "1988"}, {"1988-10-01", "1988-10-01"}, {"unknown", ""},
	} {
		if got := parseEnglishDate(tc.in); got != tc.want {
			t.Errorf("parseEnglishDate(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, name, role string }{
		{"はまじあき 著", "はまじあき", "著"},
		{"谷川流／著", "谷川流", "著"},
		{"いとうのいぢ　イラスト", "いとうのいぢ", "イラスト"},
		{"J. R. R. Tolkien", "J. R. R. Tolkien", ""},
		{"土佐有明", "土佐有明", ""},
	} {
		if n, r := splitRole(tc.in); n != tc.name || r != tc.role {
			t.Errorf("splitRole(%q) = %q, %q", tc.in, n, r)
		}
	}
	if !ContainsJapanese("ぼっち") || !ContainsJapanese("ハルヒ") || !ContainsJapanese("憂鬱") || ContainsJapanese("Example 1") {
		t.Error("ContainsJapanese")
	}
}

func TestMerge(t *testing.T) {
	if Merge(nil, nil) != nil {
		t.Error("Merge(nil) != nil")
	}
	a := &Record{Source: NDL, Title: "本", Series: "本", Volume: "1", Authors: []Author{{Name: "a"}}}
	b := &Record{Source: OpenBD, Title: "別の題", Volume: "9", Publisher: "出版社", TitleReading: "ホン",
		CoverURL: "https://cover.example.com/x.jpg", Authors: []Author{{Name: "b"}}}
	m := Merge(nil, a, b)
	if m.Title != "本" || m.Volume != "1" || m.Series != "本" || m.Publisher != "出版社" || m.TitleReading != "ホン" ||
		m.Authors[0].Name != "a" || m.CoverURL != b.CoverURL {
		t.Errorf("merged = %+v", m)
	}
	if m.SourceOf("title") != NDL || m.SourceOf("publisher") != OpenBD || m.SourceOf("authors") != NDL || m.SourceOf("volume") != NDL {
		t.Errorf("field sources = %v", m.FieldSources)
	}
	// シリーズと巻は組で取る: 先の情報源に無ければ、後の情報源の組を使う。
	m = Merge(&Record{Source: NDL, Title: "本"}, &Record{Source: OpenBD, Series: "本", Volume: "2"})
	if m.Series != "本" || m.Volume != "2" || m.SourceOf("series") != OpenBD {
		t.Errorf("pair = %+v", m)
	}
}

// fakeSources は、3 つの情報源の偽のサーバー。問い合わせを順に覚える。
type fakeSources struct {
	mu       sync.Mutex
	requests []string // "ndl ?query"・"openbd ?isbn" など
	agents   []string
	ndl      func(w http.ResponseWriter, r *http.Request)
	openbd   func(w http.ResponseWriter, r *http.Request)
	ol       func(w http.ResponseWriter, r *http.Request)
}

func (f *fakeSources) client(t *testing.T) *Client {
	t.Helper()
	srv := func(name string, h *func(http.ResponseWriter, *http.Request)) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.requests = append(f.requests, name+" "+r.URL.Path+"?"+r.URL.RawQuery)
			f.agents = append(f.agents, r.Header.Get("User-Agent"))
			f.mu.Unlock()
			if *h == nil {
				http.Error(w, "unexpected", http.StatusTeapot)
				return
			}
			(*h)(w, r)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	c := New(Options{
		UserAgent: "kuchiyose/test",
		NDLURL:    srv("ndl", &f.ndl) + "/api/sru", OpenBDURL: srv("openbd", &f.openbd) + "/v1/get",
		OpenLibraryURL: srv("ol", &f.ol),
		NDLInterval:    time.Millisecond, OpenBDInterval: time.Millisecond, OpenLibraryInterval: time.Millisecond,
		RetryWait: time.Millisecond,
	})
	c.coverURLBase = "https://covers.example.com"
	return c
}

func (f *fakeSources) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		out = append(out, strings.SplitN(r, " ", 2)[0])
	}
	return out
}

func TestLookupISBNJapanese(t *testing.T) {
	f := &fakeSources{}
	f.ndl = func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("query") != `isbn="`+isbnBocchi1+`"` || q.Get("recordSchema") != "dcndl" || q.Get("operation") != "searchRetrieve" {
			t.Errorf("ndl query = %v", q)
		}
		fmt.Fprint(w, sru(ndlBib(isbnBocchi1, "ぼっち・ざ・ろっく!", "ボッチ ザ ロック", "1", `<dc:creator>はまじあき 著</dc:creator>`)))
	}
	f.openbd = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("isbn") != isbnBocchi1 {
			t.Errorf("openbd isbn = %q", r.URL.Query().Get("isbn"))
		}
		fmt.Fprint(w, `[{"summary":{"isbn":"`+isbnBocchi1+`","title":"ぼっち・ざ・ろっく! 1","publisher":"芳文社","pubdate":"20190227","cover":"https://cover.example.com/b.jpg","author":"別の名前／著"}}]`)
	}
	c := f.client(t)

	l, err := c.LookupISBN(context.Background(), "978-4-8322-7001-5")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.names(); !slices.Equal(got, []string{"ndl", "openbd"}) {
		t.Errorf("requests = %v", got)
	}
	if !l.Found() || len(l.Results) != 2 || l.Results[0].Outcome != Found || l.Results[1].Outcome != Found {
		t.Fatalf("lookup = %+v", l)
	}
	r := l.Record
	// NDL を先に使い、NDL に無い項目(出版者・発売日)を openBD で埋める。
	if r.Title != "ぼっち・ざ・ろっく!" || r.Volume != "1" || r.Publisher != "芳文社" || r.ReleaseDate != "2019-02-27" ||
		r.Authors[0].Name != "はまじあき" || r.SourceOf("publisher") != OpenBD || r.SourceOf("title") != NDL {
		t.Errorf("merged = %+v", r)
	}
	wantCovers := []string{"https://cover.example.com/b.jpg", "https://covers.example.com/b/isbn/" + isbnBocchi1 + "-L.jpg?default=false"}
	if !slices.Equal(l.CoverURLs, wantCovers) || r.CoverURL != wantCovers[0] {
		t.Errorf("covers = %v, record cover = %q", l.CoverURLs, r.CoverURL)
	}
	if len(l.Results[0].Payload) == 0 || l.Results[0].QueryKind != "isbn" || l.Results[0].Query != isbnBocchi1 {
		t.Errorf("ndl result = %+v", l.Results[0])
	}
	// 保存した応答から読み直せる。
	recs, err := RecordsFromPayload(NDL, "isbn", isbnBocchi1, l.Results[0].Payload)
	if err != nil || len(recs) != 1 || recs[0].Title != "ぼっち・ざ・ろっく!" {
		t.Errorf("from payload: %v, %v", recs, err)
	}
	for _, ua := range f.agents {
		if ua != "kuchiyose/test" {
			t.Errorf("User-Agent = %q", ua)
		}
	}
}

func TestLookupISBNFailuresAndNotFound(t *testing.T) {
	f := &fakeSources{}
	f.ndl = func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", http.StatusInternalServerError) }
	f.openbd = func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[null]`) }
	c := f.client(t)
	l, err := c.LookupISBN(context.Background(), isbnHaruhi)
	if err != nil {
		t.Fatal(err)
	}
	if l.Found() || len(l.Results) != 2 {
		t.Fatalf("lookup = %+v", l)
	}
	var se *StatusError
	if l.Results[0].Outcome != Failed || !errors.As(l.Results[0].Err, &se) || se.Code != 500 {
		t.Errorf("ndl = %+v", l.Results[0])
	}
	if l.Results[1].Outcome != NotFound || l.Results[1].Payload != nil {
		t.Errorf("openbd = %+v", l.Results[1])
	}
	if _, err := c.LookupISBN(context.Background(), "4910000000008"); !errors.Is(err, ErrBadISBN) {
		t.Errorf("magazine: err = %v", err)
	}
}

func TestLookupISBNForeign(t *testing.T) {
	f := &fakeSources{}
	f.ol = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/books" || r.URL.Query().Get("bibkeys") != "ISBN:"+isbnEnglish || r.URL.Query().Get("jscmd") != "data" {
			t.Errorf("ol request = %s", r.URL)
		}
		fmt.Fprint(w, `{"ISBN:`+isbnEnglish+`":{"title":"An Example Book","publish_date":"1988","cover":{"large":"https://covers.example.com/b/id/1-L.jpg"}}}`)
	}
	c := f.client(t)
	l, err := c.LookupISBN(context.Background(), isbnEnglish)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.names(); !slices.Equal(got, []string{"ol"}) {
		t.Errorf("requests = %v", got)
	}
	if !l.Found() || l.Record.Title != "An Example Book" || l.Record.ReleaseDate != "1988" ||
		!slices.Equal(l.CoverURLs, []string{"https://covers.example.com/b/id/1-L.jpg"}) {
		t.Errorf("lookup = %+v", l.Record)
	}
}

func TestSearchTitleRouting(t *testing.T) {
	f := &fakeSources{}
	f.ndl = func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("query"); q != `title="ぼっち \"ざ\"" AND mediatype="books"` {
			t.Errorf("ndl query = %q", q)
		}
		fmt.Fprint(w, sru(ndlBib(isbnBocchi1, "ぼっち・ざ・ろっく!", "ボッチ ザ ロック", "1", "")))
	}
	f.ol = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search.json" || r.URL.Query().Get("title") != "an example" {
			t.Errorf("ol request = %s", r.URL)
		}
		fmt.Fprint(w, `{"docs":[]}`)
	}
	c := f.client(t)
	r := c.SearchTitle(context.Background(), ` ぼっち "ざ" `)
	if r.Source != NDL || r.Outcome != Found || len(r.Records) != 1 {
		t.Errorf("japanese title = %+v", r)
	}
	r = c.SearchTitle(context.Background(), "an example")
	if r.Source != OpenLibrary || r.Outcome != NotFound {
		t.Errorf("english title = %+v", r)
	}
	if got := f.names(); !slices.Equal(got, []string{"ndl", "ol"}) {
		t.Errorf("requests = %v", got)
	}
}

func TestSearchNewVolumes(t *testing.T) {
	f := &fakeSources{}
	f.ndl = func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("query"); q != `title="An Example" AND from="2025" AND mediatype="books"` {
			t.Errorf("ndl query = %q", q)
		}
		fmt.Fprint(w, sruNotFound)
	}
	c := f.client(t)
	// 英字の書名でも NDL に問い合わせる。
	r := c.SearchNewVolumes(context.Background(), " An Example ", 2025)
	if r.Source != NDL || r.Outcome != NotFound {
		t.Errorf("result = %+v", r)
	}
}

func TestNDLRetryOn429(t *testing.T) {
	f := &fakeSources{}
	var n int
	f.ndl = func(w http.ResponseWriter, r *http.Request) {
		n++
		switch n {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			// NDL は本文の XML で 429 を返すことがある。
			fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><error><code>429</code><message>Too Many Requests</message></error>`)
		default:
			fmt.Fprint(w, sru(ndlBib(isbnBocchi1, "ぼっち・ざ・ろっく!", "", "1", "")))
		}
	}
	f.openbd = func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[null]`) }
	c := f.client(t)
	l, _ := c.LookupISBN(context.Background(), isbnBocchi1)
	if n != 3 || l.Results[0].Outcome != Found {
		t.Errorf("attempts = %d, result = %+v", n, l.Results[0])
	}

	// 429 が続けば、上限の回数で諦める。
	n = 0
	f.ndl = func(w http.ResponseWriter, r *http.Request) { n++; w.WriteHeader(http.StatusTooManyRequests) }
	l, _ = c.LookupISBN(context.Background(), isbnBocchi1)
	if n != MaxRetries+1 || !errors.Is(l.Results[0].Err, ErrThrottled) {
		t.Errorf("attempts = %d, err = %v", n, l.Results[0].Err)
	}

	// Retry-After が上限より長ければ、待たずに諦める。
	n = 0
	f.ndl = func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	start := time.Now()
	l, _ = c.LookupISBN(context.Background(), isbnBocchi1)
	if n != 1 || !errors.Is(l.Results[0].Err, ErrThrottled) || time.Since(start) > 5*time.Second {
		t.Errorf("attempts = %d, err = %v", n, l.Results[0].Err)
	}
}

func TestFetcherLimits(t *testing.T) {
	big := strings.Repeat("x", 2048)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chunked" {
			w.(http.Flusher).Flush() // Content-Length を付けない
		}
		fmt.Fprint(w, big)
	}))
	defer srv.Close()
	f := &fetcher{client: srv.Client(), userAgent: "kuchiyose/test", maxBytes: 1024, limiter: newLimiter(0), retryWait: time.Millisecond}
	for _, p := range []string{"/", "/chunked"} {
		if _, _, err := f.get(context.Background(), srv.URL+p, ""); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", p, err)
		}
	}
	f.maxBytes = 4096
	if body, _, err := f.get(context.Background(), srv.URL, ""); err != nil || len(body) != len(big) {
		t.Errorf("within limit: %d bytes, %v", len(body), err)
	}

	// 時間切れ。
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	f.client = &http.Client{Timeout: 50 * time.Millisecond}
	if _, _, err := f.get(context.Background(), slow.URL, ""); err == nil {
		t.Error("timeout: no error")
	}
}

func TestLimiterSpacing(t *testing.T) {
	l := newLimiter(30 * time.Millisecond)
	ctx := context.Background()
	start := time.Now()
	for range 3 {
		if err := l.wait(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 60*time.Millisecond {
		t.Errorf("3 waits took %v, want >= 60ms", d)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	l.delay(time.Hour)
	if err := l.wait(cctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled wait: %v", err)
	}
}

// 図書でない資料(雑誌の記事・映像資料など)は結果から除く。資料の種別が無い書誌と、図書と楽譜の両方の書誌は残す。
func TestNDLBooksOnly(t *testing.T) {
	mt := func(uris ...string) string {
		var b strings.Builder
		for _, u := range uris {
			b.WriteString(`<dcndl:materialType rdf:resource="` + u + `" rdfs:label="x"/>`)
		}
		return b.String()
	}
	const (
		book    = "http://ndl.go.jp/ndltype/Book"
		score   = "http://ndl.go.jp/ndltype/MusicScore"
		article = "http://ndl.go.jp/ndltype/Article"
		video   = "http://purl.org/dc/dcmitype/MovingImage"
		bluray  = "http://ndl.go.jp/ndltype/Blu-rayDisc"
	)
	body := sru(
		ndlBib(isbnBocchi1, "図書の本", "", "", mt(book)),
		ndlBib(isbnBocchi2, "楽譜の本", "", "", mt(book, score)),
		ndlBib(isbnHaruhi, "種別の無い本", "", "", ""),
		ndlBib(isbnEnglish, "雑誌の記事", "", "", mt(article)),
		ndlBib(isbnEnglish, "映像の資料", "", "", mt(video, bluray)),
	)
	recs, err := parseNDL([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, r := range recs {
		titles = append(titles, r.Title)
	}
	if want := []string{"図書の本", "楽譜の本", "種別の無い本"}; !slices.Equal(titles, want) {
		t.Fatalf("titles = %v, want %v", titles, want)
	}
}

// 巻の項目があって、書名の末尾に巻が無い書誌は、書名の全体をシリーズにしない。
func TestNDLSeriesNotWholeTitle(t *testing.T) {
	body := sru(
		ndlBib(isbnBocchi1, "雑誌の名前. vol.03 (特集の名前/別の特集)", "", "vol.03 (特集の名前/別の特集)", ""),
		ndlBib(isbnBocchi2, "本の題 : 劇場版 0.5 副題", "", "0.5", ""),
		ndlBib(isbnHaruhi, "長い書名の本", "", "1", ""),
	)
	recs, err := parseNDL([]byte(body))
	if err != nil || len(recs) != 3 {
		t.Fatalf("%v, %v", recs, err)
	}
	for i, want := range []string{"雑誌の名前", "本の題", ""} {
		if recs[i].Series != want {
			t.Errorf("%q: series = %q, want %q", recs[i].Title, recs[i].Series, want)
		}
	}
}

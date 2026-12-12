package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"kuchiyose/internal/isbn"
)

const (
	// openLibraryURL は、Open Library の API の根元。
	openLibraryURL = "https://openlibrary.org"
	// openLibraryCoversURL は、Open Library の表紙の画像の根元。
	openLibraryCoversURL = "https://covers.openlibrary.org"
)

type openLibrary struct {
	base string
	f    *fetcher
}

// lookupISBN は、Books API(/api/books?jscmd=data)で引く。1 回の問い合わせで、版ごとの書名・著者名・出版者・発売日・表紙が取れる。
// (/isbn/{isbn}.json は著者がキーだけで、名前を取るのにもう 1 回問い合わせが要る。)
func (o *openLibrary) lookupISBN(ctx context.Context, code string) Result {
	r := Result{Source: OpenLibrary, QueryKind: "isbn", Query: code}
	u := o.base + "/api/books?" + url.Values{
		"bibkeys": {"ISBN:" + code}, "format": {"json"}, "jscmd": {"data"},
	}.Encode()
	body, ct, err := o.f.get(ctx, u, "application/json")
	if err != nil {
		r.Outcome, r.Err = Failed, err
		return r
	}
	rec, err := parseOpenLibraryBook(body, code)
	if err != nil {
		r.Outcome, r.Err = Failed, err
		return r
	}
	if rec == nil {
		r.Outcome = NotFound
		return r
	}
	r.Outcome, r.Records, r.Payload, r.ContentType = Found, []Record{*rec}, body, ct
	return r
}

type olBook struct {
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	PublishDate string `json:"publish_date"`
	Authors     []struct {
		Name string `json:"name"`
	} `json:"authors"`
	Publishers []struct {
		Name string `json:"name"`
	} `json:"publishers"`
	Cover struct {
		Large  string `json:"large"`
		Medium string `json:"medium"`
	} `json:"cover"`
}

// parseOpenLibraryBook は、Books API の応答({"ISBN:…": {...}}。無ければ {})から本を読む。無ければ nil。
func parseOpenLibraryBook(body []byte, code string) (*Record, error) {
	var m map[string]olBook
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("openlibrary: %w", err)
	}
	b, ok := m["ISBN:"+code]
	if !ok || strings.TrimSpace(b.Title) == "" {
		return nil, nil
	}
	r := Record{Source: OpenLibrary, ISBN: code,
		Title: strings.TrimSpace(b.Title), Subtitle: strings.TrimSpace(b.Subtitle),
		ReleaseDate: parseEnglishDate(b.PublishDate)}
	r.Series, r.Volume = seriesAndVolume(r.Title, "", "")
	for _, a := range b.Authors {
		if n := strings.TrimSpace(a.Name); n != "" {
			r.Authors = append(r.Authors, Author{Name: n})
		}
	}
	if len(b.Publishers) > 0 {
		r.Publisher = strings.TrimSpace(b.Publishers[0].Name)
	}
	r.CoverURL = b.Cover.Large
	if r.CoverURL == "" {
		r.CoverURL = b.Cover.Medium
	}
	return &r, nil
}

// parseEnglishDate は、Open Library の publish_date("October 1, 1988"・"Oct 1988"・"1988"・"1988-10-01" など)を §6.1 の形にする。
func parseEnglishDate(s string) string {
	s = strings.TrimSpace(s)
	for _, layout := range []struct{ layout, out string }{
		{"January 2, 2006", "2006-01-02"}, {"Jan 2, 2006", "2006-01-02"}, {"2 January 2006", "2006-01-02"},
		{"January 2006", "2006-01"}, {"Jan 2006", "2006-01"}, {"2006-01-02", "2006-01-02"}, {"2006-01", "2006-01"},
	} {
		if t, err := time.Parse(layout.layout, s); err == nil {
			return t.Format(layout.out)
		}
	}
	// 分からない書き方は、4 桁の年だけ取る("c1988"・"1988?" など)。
	for _, run := range digitRuns.FindAllString(s, -1) {
		if len(run) == 4 {
			return run
		}
	}
	return ""
}

func (o *openLibrary) searchTitle(ctx context.Context, title string) Result {
	r := Result{Source: OpenLibrary, QueryKind: "title", Query: title}
	u := o.base + "/search.json?" + url.Values{
		"title":  {title},
		"limit":  {strconv.Itoa(SearchMaxRecords)},
		"fields": {"title,subtitle,author_name,isbn,publisher,language,cover_i,first_publish_year"},
	}.Encode()
	body, ct, err := o.f.get(ctx, u, "application/json")
	if err != nil {
		r.Outcome, r.Err = Failed, err
		return r
	}
	recs, err := parseOpenLibrarySearch(body)
	if err != nil {
		r.Outcome, r.Err = Failed, err
		return r
	}
	if len(recs) == 0 {
		r.Outcome = NotFound
		return r
	}
	r.Outcome, r.Records, r.Payload, r.ContentType = Found, recs, body, ct
	return r
}

type olSearch struct {
	Docs []struct {
		Title            string   `json:"title"`
		Subtitle         string   `json:"subtitle"`
		AuthorName       []string `json:"author_name"`
		ISBN             []string `json:"isbn"`
		Publisher        []string `json:"publisher"`
		Language         []string `json:"language"`
		CoverI           int64    `json:"cover_i"`
		FirstPublishYear int      `json:"first_publish_year"`
	} `json:"docs"`
}

// parseOpenLibrarySearch は、検索の応答から本を読む。検索の 1 件は「作品」で、ISBN はその作品の版の
// どれかなので、並びの中で最初の ISBN-13(978・979)を使う。
func parseOpenLibrarySearch(body []byte) ([]Record, error) {
	var s olSearch
	if err := json.Unmarshal(body, &s); err != nil {
		return nil, fmt.Errorf("openlibrary: %w", err)
	}
	var out []Record
	for _, d := range s.Docs {
		if strings.TrimSpace(d.Title) == "" {
			continue
		}
		r := Record{Source: OpenLibrary, Title: strings.TrimSpace(d.Title), Subtitle: strings.TrimSpace(d.Subtitle)}
		r.Series, r.Volume = seriesAndVolume(r.Title, "", "")
		for _, n := range d.AuthorName {
			if n = strings.TrimSpace(n); n != "" {
				r.Authors = append(r.Authors, Author{Name: n})
			}
		}
		for _, c := range d.ISBN {
			if len(c) == 13 && isbn.Classify(c) == isbn.KindBook {
				r.ISBN = c
				break
			}
		}
		if len(d.Publisher) > 0 {
			r.Publisher = strings.TrimSpace(d.Publisher[0])
		}
		if len(d.Language) == 1 {
			r.Language = language(d.Language[0])
		}
		if d.FirstPublishYear >= 1000 && d.FirstPublishYear <= 9999 {
			r.ReleaseDate = strconv.Itoa(d.FirstPublishYear)
		}
		if d.CoverI > 0 {
			r.CoverURL = openLibraryCoversURL + "/b/id/" + strconv.FormatInt(d.CoverI, 10) + "-L.jpg"
		}
		out = append(out, r)
	}
	return out, nil
}

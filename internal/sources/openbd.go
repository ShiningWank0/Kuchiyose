package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// openBDURL は、openBD の書誌の取得の API。
const openBDURL = "https://api.openbd.jp/v1/get"

type openBD struct {
	base string
	f    *fetcher
}

func (o *openBD) lookupISBN(ctx context.Context, code string) Result {
	r := Result{Source: OpenBD, QueryKind: "isbn", Query: code}
	body, ct, err := o.f.get(ctx, o.base+"?isbn="+url.QueryEscape(code), "application/json")
	if err != nil {
		r.Outcome, r.Err = Failed, err
		return r
	}
	rec, err := parseOpenBD(body, code)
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

// openBD は書名で探せない。§5.2 で書名は NDL か Open Library なので、呼ばれない。
func (o *openBD) searchTitle(ctx context.Context, title string) Result {
	return Result{Source: OpenBD, QueryKind: "title", Query: title, Outcome: Failed,
		Err: fmt.Errorf("openbd: title search is not supported")}
}

// oneOrMany は、1 つの値でも配列でも読める JSON の値(openBD の ONIX の項目は、どちらでも来ることがある)。
type oneOrMany[T any] []T

func (m *oneOrMany[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '[' {
		var vs []T
		if err := json.Unmarshal(b, &vs); err != nil {
			return err
		}
		*m = vs
		return nil
	}
	if bytes.Equal(b, []byte("null")) {
		*m = nil
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*m = []T{v}
	return nil
}

type onixText struct {
	Content      string `json:"content"`
	CollationKey string `json:"collationkey"`
}

type openBDItem struct {
	Summary struct {
		ISBN      string `json:"isbn"`
		Title     string `json:"title"`
		Publisher string `json:"publisher"`
		Pubdate   string `json:"pubdate"`
		Cover     string `json:"cover"`
		Author    string `json:"author"`
		// summary.volume はレーベルの通し番号なので読まない(§5.2)。summary.series もレーベルが入るので読まない。
	} `json:"summary"`
	Onix struct {
		DescriptiveDetail struct {
			TitleDetail oneOrMany[struct {
				TitleElement oneOrMany[struct {
					TitleText onixText `json:"TitleText"`
					Subtitle  onixText `json:"Subtitle"`
				}] `json:"TitleElement"`
			}] `json:"TitleDetail"`
			Contributor oneOrMany[struct {
				PersonName      onixText          `json:"PersonName"`
				ContributorRole oneOrMany[string] `json:"ContributorRole"`
			}] `json:"Contributor"`
			Language oneOrMany[struct {
				LanguageCode string `json:"LanguageCode"`
			}] `json:"Language"`
		} `json:"DescriptiveDetail"`
	} `json:"onix"`
}

// onixRoles は、ONIX の ContributorRole(List 17)のうち、よく出るもの。知らない役割は空にする。
var onixRoles = map[string]string{
	"A01": "著", "A12": "画", "A38": "原作", "A08": "写真", "B01": "編", "B06": "訳",
}

// parseOpenBD は、openBD の応答(要求した ISBN ごとの配列。無ければ null)から本を読む。無ければ nil。
func parseOpenBD(body []byte, code string) (*Record, error) {
	var items []*openBDItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("openbd: %w", err)
	}
	for _, it := range items {
		if it == nil {
			continue
		}
		if rec := it.record(); rec.Title != "" && (rec.ISBN == "" || rec.ISBN == code) {
			rec.ISBN = code
			return &rec, nil
		}
	}
	return nil, nil
}

func (it *openBDItem) record() Record {
	r := Record{Source: OpenBD}
	if c := strings.ReplaceAll(strings.TrimSpace(it.Summary.ISBN), "-", ""); len(c) == 13 {
		r.ISBN = c
	}
	dd := it.Onix.DescriptiveDetail
	for _, td := range dd.TitleDetail {
		for _, te := range td.TitleElement {
			if r.Title == "" {
				r.Title = strings.TrimSpace(te.TitleText.Content)
				r.TitleReading = strings.TrimSpace(te.TitleText.CollationKey)
				r.Subtitle = strings.TrimSpace(te.Subtitle.Content)
			}
		}
	}
	if r.Title == "" {
		r.Title = strings.TrimSpace(it.Summary.Title)
	}
	// シリーズ名と巻は、NDL と同じく書名の末尾の巻から決める。
	r.Series, r.Volume = seriesAndVolume(r.Title, "", "")
	r.Publisher = strings.TrimSpace(it.Summary.Publisher)
	r.ReleaseDate = parseDate(it.Summary.Pubdate)
	r.CoverURL = strings.TrimSpace(it.Summary.Cover)
	for _, l := range dd.Language {
		if lang := language(l.LanguageCode); lang != "" {
			r.Language = lang
			break
		}
	}
	for _, c := range dd.Contributor {
		name := strings.TrimSpace(c.PersonName.Content)
		if name == "" {
			continue
		}
		role := ""
		for _, code := range c.ContributorRole {
			if role = onixRoles[code]; role != "" {
				break
			}
		}
		r.Authors = append(r.Authors, Author{Name: name, Role: role})
	}
	if len(r.Authors) == 0 {
		// summary.author は "谷川流／著 いとうのいぢ／イラスト" のように、空白で区切った "名前／役割" の並び。
		for _, part := range strings.Fields(it.Summary.Author) {
			if name, role := splitRole(part); name != "" {
				r.Authors = append(r.Authors, Author{Name: name, Role: role})
			}
		}
	}
	return r
}

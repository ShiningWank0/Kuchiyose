package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"kuchiyose/internal/books"
)

// 画面のフォームの本文の上限。
const maxFormBytes = 64 << 10

// parseForm は、POST のフォームを読む。大きすぎる本文は断る。
func parseForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return false
	}
	return true
}

// 持ち方・形・確認の結果の、画面に出す言葉。
var ownershipLabels = map[books.Ownership]string{
	books.Owned:    "所持",
	books.Wanted:   "購入予定",
	books.Released: "手放した",
}

func formatLabel(b *books.Book) string {
	switch {
	case b.FormatPaper && b.FormatEbook:
		return "紙と電子"
	case b.FormatEbook:
		return "電子"
	default:
		return "紙"
	}
}

// bookValues は、本の編集と手入力の登録のフォームの値。画面に戻すときも、入れたままの文字で持つ。
type bookValues struct {
	ISBN, Title, TitleReading, Subtitle string
	Series, Volume, EditionName         string
	Authors                             string // 1 行に 1 人。「名前(役割)」
	Publisher, ReleaseDate, Language    string
	Ownership                           string
	FormatPaper, FormatEbook, IsRead    bool
	Copies                              string
	Location, Memo                      string
	Tags                                string // 登録のときだけ。読点かカンマで区切る
}

func valuesFromForm(f url.Values) bookValues {
	g := func(k string) string { return strings.TrimSpace(f.Get(k)) }
	return bookValues{
		ISBN: g("isbn"), Title: g("title"), TitleReading: g("title_reading"), Subtitle: g("subtitle"),
		Series: g("series"), Volume: g("volume"), EditionName: g("edition_name"),
		Authors:   strings.TrimSpace(f.Get("authors")),
		Publisher: g("publisher"), ReleaseDate: g("release_date"), Language: g("language"),
		Ownership:   g("ownership"),
		FormatPaper: f.Get("format_paper") == "1", FormatEbook: f.Get("format_ebook") == "1",
		IsRead: f.Get("is_read") == "1",
		Copies: g("copies"), Location: g("location"),
		Memo: strings.TrimSpace(f.Get("memo")),
		Tags: g("tags"),
	}
}

func valuesFromBook(b *books.Book) bookValues {
	return bookValues{
		ISBN: b.ISBN, Title: b.Title, TitleReading: b.TitleReading, Subtitle: b.Subtitle,
		Series: b.Series, Volume: b.Volume, EditionName: b.EditionName,
		Authors:   formatAuthors(b.Authors, "\n"),
		Publisher: b.Publisher, ReleaseDate: b.ReleaseDate, Language: b.Language,
		Ownership:   string(b.Ownership),
		FormatPaper: b.FormatPaper, FormatEbook: b.FormatEbook, IsRead: b.IsRead,
		Copies: strconv.Itoa(b.Copies), Location: b.Location, Memo: b.Memo,
	}
}

// errFormInput は、フォームの値を読めなかったこと(books.ErrInvalid と同じに扱う)。
var errFormInput = fmt.Errorf("%w: form", books.ErrInvalid)

func (v bookValues) copies() (int, error) {
	if v.Copies == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(v.Copies)
	if err != nil {
		return 0, fmt.Errorf("%w: copies must be at least 1", errFormInput)
	}
	return n, nil
}

func (v bookValues) ownership() (books.Ownership, error) {
	o := books.Ownership(v.Ownership)
	if _, ok := ownershipLabels[o]; !ok {
		return "", fmt.Errorf("%w: ownership", errFormInput)
	}
	return o, nil
}

func (v bookValues) input() (books.Input, error) {
	n, err := v.copies()
	if err != nil {
		return books.Input{}, err
	}
	o, err := v.ownership()
	if err != nil {
		return books.Input{}, err
	}
	if o == books.Released {
		// 手放した本を新しく登録することはない。
		return books.Input{}, fmt.Errorf("%w: ownership", errFormInput)
	}
	return books.Input{
		ISBN: v.ISBN, Title: v.Title, TitleReading: v.TitleReading, Subtitle: v.Subtitle,
		Series: v.Series, Volume: v.Volume, EditionName: v.EditionName,
		Publisher: v.Publisher, ReleaseDate: v.ReleaseDate, Language: v.Language,
		Authors:   parseAuthors(v.Authors),
		Ownership: o, FormatPaper: v.FormatPaper, FormatEbook: v.FormatEbook, IsRead: v.IsRead,
		Copies: n, Location: v.Location, Memo: v.Memo,
		Tags: splitTags(v.Tags),
	}, nil
}

func (v bookValues) patch() (books.Patch, error) {
	n, err := v.copies()
	if err != nil {
		return books.Patch{}, err
	}
	o, err := v.ownership()
	if err != nil {
		return books.Patch{}, err
	}
	authors := parseAuthors(v.Authors)
	return books.Patch{
		ISBN: &v.ISBN, Title: &v.Title, TitleReading: &v.TitleReading, Subtitle: &v.Subtitle,
		Series: &v.Series, Volume: &v.Volume, EditionName: &v.EditionName,
		Publisher: &v.Publisher, ReleaseDate: &v.ReleaseDate, Language: &v.Language,
		Authors:   &authors,
		Ownership: &o, FormatPaper: &v.FormatPaper, FormatEbook: &v.FormatEbook, IsRead: &v.IsRead,
		Copies: &n, Location: &v.Location, Memo: &v.Memo,
	}, nil
}

// parseAuthors は、1 行に 1 人の「名前」か「名前(役割)」を読む。括弧は全角でも半角でもよい。
func parseAuthors(s string) []books.Author {
	var out []books.Author
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		a := books.Author{Name: line}
		for _, p := range [][2]string{{"(", ")"}, {"（", "）"}} {
			if !strings.HasSuffix(line, p[1]) {
				continue
			}
			if i := strings.LastIndex(line, p[0]); i > 0 {
				a = books.Author{
					Name: strings.TrimSpace(line[:i]),
					Role: strings.TrimSpace(strings.TrimSuffix(line[i+len(p[0]):], p[1])),
				}
				break
			}
		}
		out = append(out, a)
	}
	return out
}

func formatAuthors(as []books.Author, sep string) string {
	parts := make([]string, len(as))
	for i, a := range as {
		parts[i] = a.Name
		if a.Role != "" {
			parts[i] += "(" + a.Role + ")"
		}
	}
	return strings.Join(parts, sep)
}

// splitTags は、読点・カンマ(全角も)で区切ったタグを読む。
func splitTags(s string) []string {
	var out []string
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '、' || r == '，' }) {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// inputMessage は、入力の誤りを画面に出す言葉にする。
func inputMessage(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "title is required"):
		return "タイトルを入力してください。"
	case strings.Contains(msg, "isbn"):
		return "ISBNが正しくありません。10桁か13桁で入力してください。"
	case strings.Contains(msg, "release date"):
		return "発売日は2026・2026-12・2026-12-01のいずれかの形式で入力してください。"
	case strings.Contains(msg, "format"):
		return "紙か電子のどちらかを選択してください。"
	case strings.Contains(msg, "copies"):
		return "冊数は1以上の数で入力してください。"
	case strings.Contains(msg, "author name"):
		return "著者の名前が空の行があります。"
	case strings.Contains(msg, "tag name"):
		return "タグ名が正しくありません（空欄と「;」は使えません）。"
	case strings.Contains(msg, "ownership"):
		return "状態を選択してください。"
	}
	return "入力内容が正しくありません。"
}

// 画面の上に出す知らせ。POST の後の移動先に ?n=<鍵> で付ける(文字そのものは URL に入れない)。
var notices = map[string]string{
	"added":       "登録しました。",
	"moved":       "購入予定から所持へ移動しました。",
	"saved":       "保存しました。",
	"coversaved":  "表紙を保存しました。",
	"deleted":     "削除しました。",
	"conflict":    "別の端末で先に変更されていたため、保存していません。現在の内容を確認してください。",
	"badtag":      "タグ名が正しくありません（空欄と「;」は使えません）。",
	"refetched":   "書誌情報を再取得しました。手動編集した項目は維持されています。",
	"notfound":    "書誌データベースに見つかりませんでした。書誌情報の自動更新で再度検索します。",
	"fetchfailed": "書誌データベースへの問い合わせに失敗しました。しばらく待ってから、もう一度お試しください。",
	"noisbn":      "ISBNのない本は、書誌情報を再取得できません。",

	"releaseadded":    "購入予定に追加しました。",
	"releasedeclined": "新刊を見送りました。「確認済み」タブから後から購入予定に追加できます。",
	"releaseanswered": "確認済みの新刊です。",
	"searchagain":     "検索結果の有効期限が切れました。もう一度「検索」を押してください。",
	"searchinvalid":   "この本は追加できませんでした（タイトルやISBNを読み取れませんでした）。手動で登録してください。",
	"badtime":         "時刻は04:00のような形式で入力してください。",
	"tagrenamed":      "タグ名を変更しました。",
	"tagexists":       "同じ名前のタグがすでにあるため、変更していません。",
	"tagmissing":      "そのタグはすでに削除されています。",
}

func noticeOf(r *http.Request) string { return notices[r.URL.Query().Get("n")] }

func isInvalid(err error) bool { return errors.Is(err, books.ErrInvalid) }

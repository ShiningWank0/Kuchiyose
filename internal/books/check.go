package books

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"kuchiyose/internal/isbn"
	"kuchiyose/internal/normalize"
)

// Probe は、確かめたい本(§10・§13)。スキャンした本の情報(後の PR で情報源から取る)や、登録済みの本から作る。
type Probe struct {
	// ISBN-10 か ISBN-13。空ならタイトルで探す(§10)。
	ISBN         string
	Title        string
	TitleReading string
	Series       string
	Volume       string
	FirstAuthor  string
}

// ProbeOf は、登録済みの本から Probe を作る。
func ProbeOf(b *Book) Probe {
	p := Probe{ISBN: b.ISBN, Title: b.Title, TitleReading: b.TitleReading, Series: b.Series, Volume: b.Volume}
	if len(b.Authors) > 0 {
		p.FirstAuthor = b.Authors[0].Name
	}
	return p
}

// sameVolume は、巻の表記 a と b が同じ巻かを返す。両方が数字の巻なら番号で、
// 両方が数字でない巻なら整えた表記で比べる。片方だけ数字なら違う巻。
func sameVolume(a, b string) bool {
	an, aok := normalize.VolumeNumber(a)
	bn, bok := normalize.VolumeNumber(b)
	switch {
	case aok && bok:
		return an == bn
	case aok != bok:
		return false
	}
	return normalize.Key(a) == normalize.Key(b)
}

func firstAuthorKey(b *Book) string {
	if len(b.Authors) == 0 {
		return ""
	}
	return normalize.Key(b.Authors[0].Name)
}

// findEditions は、p の別の版の本を返す(§13)。持ち方は問わない。exclude の ID の本は除く。
//
// 別の版 = ISBN が違い(どちらかの ISBN が空なら違うとみなす)、次のどちらかに当たる本:
//
//	(a) 整えたシリーズ名と巻が同じ。シリーズか巻が空なら (a) では比べない。
//	(b) 整えたタイトルの読みと、最初の著者が同じ。ただし両方に巻があって巻が違えば別の本
//	    (同じシリーズの別の巻はタイトルの読みと著者が同じことが多いため)。
//
// 「別の本として扱う」の印の付いた本は比べない。
func findEditions(ctx context.Context, q querier, p Probe, exclude map[string]bool) ([]*Book, error) {
	var conds []string
	var args []any
	seriesKey := normalize.SeriesKey(p.Series)
	volume := strings.TrimSpace(p.Volume)
	if seriesKey != "" && volume != "" {
		conds = append(conds, `b.series_norm = ?`)
		args = append(args, seriesKey)
	}
	reading := normalize.Search(p.TitleReading)
	author := normalize.Key(p.FirstAuthor)
	if reading != "" && author != "" {
		conds = append(conds, `b.title_reading_norm = ?`)
		args = append(args, reading)
	}
	if len(conds) == 0 {
		return nil, nil
	}
	cands, err := queryBooks(ctx, q, `SELECT `+bookColumns+` FROM books b
WHERE b.distinct_edition = 0 AND (`+strings.Join(conds, " OR ")+`)
ORDER BY b.created_at, b.rowid`, args...)
	if err != nil {
		return nil, err
	}
	var out []*Book
	for _, b := range cands {
		if exclude[b.ID] || (p.ISBN != "" && b.ISBN == p.ISBN) {
			continue
		}
		byA := seriesKey != "" && volume != "" && b.SeriesKey == seriesKey && b.Volume != "" && sameVolume(b.Volume, volume)
		byB := reading != "" && author != "" && b.TitleReadingNorm == reading && firstAuthorKey(b) == author &&
			!(volume != "" && b.Volume != "" && !sameVolume(volume, b.Volume))
		if byA || byB {
			out = append(out, b)
		}
	}
	return out, nil
}

// Editions は、本 id の別の版の本を返す(§13)。持ち方は問わない。
// 本 id に「別の本として扱う」の印があれば、何も返さない。無ければ ErrNotFound。
func (s *Store) Editions(ctx context.Context, id string) ([]*Book, error) {
	b, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.DistinctEdition {
		return nil, nil
	}
	return findEditions(ctx, s.db, ProbeOf(b), map[string]bool{b.ID: true})
}

// Status は、持っているかの確認の結果(§10)。上ほど優先。
type Status string

const (
	StatusOwnedPaper      Status = "owned_paper"      // 持っています(紙)
	StatusOwnedEbook      Status = "owned_ebook"      // 電子版で持っています
	StatusOtherEdition    Status = "other_edition"    // 別の版を持っています(版の名前)
	StatusPreviouslyOwned Status = "previously_owned" // 前に持っていました
	StatusNotOwned        Status = "not_owned"        // 持っていません
)

// CheckResult は、持っているかの確認の結果。
type CheckResult struct {
	Status Status
	// 結果のもとになった本(持っている本・別の版・手放した本)。持っていなければ空。
	Books []*Book
	// 別の版のとき、その版の名前(空でないものを、重ねずに)。
	EditionNames []string
}

// Check は、p の本を持っているかを確かめる(§10)。ISBN があれば ISBN で、無ければタイトルで同じ本を探す。
// 買う予定の本は、持っていない本として扱う(結果に出さない)。
func (s *Store) Check(ctx context.Context, p Probe) (*CheckResult, error) {
	var same []*Book
	var err error
	switch {
	case strings.TrimSpace(p.ISBN) != "":
		code, perr := isbn.Parse(p.ISBN)
		if perr != nil {
			return nil, fmt.Errorf("%w: isbn: %w", ErrInvalid, perr)
		}
		p.ISBN = code
		same, err = queryBooks(ctx, s.db, `SELECT `+bookColumns+` FROM books b WHERE b.isbn = ? ORDER BY b.created_at, b.rowid`, code)
	case normalize.Search(p.Title) != "":
		same, err = queryBooks(ctx, s.db, `SELECT `+bookColumns+` FROM books b WHERE b.title_norm = ? ORDER BY b.created_at, b.rowid`,
			normalize.Search(p.Title))
	default:
		return nil, fmt.Errorf("%w: isbn or title is required", ErrInvalid)
	}
	if err != nil {
		return nil, err
	}

	pick := func(f func(*Book) bool) []*Book {
		var out []*Book
		for _, b := range same {
			if f(b) {
				out = append(out, b)
			}
		}
		return out
	}
	if bs := pick(func(b *Book) bool { return b.Ownership == Owned && b.FormatPaper }); len(bs) > 0 {
		return &CheckResult{Status: StatusOwnedPaper, Books: bs}, nil
	}
	if bs := pick(func(b *Book) bool { return b.Ownership == Owned && b.FormatEbook }); len(bs) > 0 {
		return &CheckResult{Status: StatusOwnedEbook, Books: bs}, nil
	}

	// 別の版。同じ本が登録済みで「別の本として扱う」の印があれば比べない。
	// 渡された情報が足りなければ、登録済みの同じ本の情報で補う。
	if !slices.ContainsFunc(same, func(b *Book) bool { return b.DistinctEdition }) {
		exclude := map[string]bool{}
		for _, b := range same {
			exclude[b.ID] = true
		}
		if len(same) > 0 {
			fill(&p, ProbeOf(same[0]))
		}
		eds, err := findEditions(ctx, s.db, p, exclude)
		if err != nil {
			return nil, err
		}
		var owned []*Book
		var names []string
		for _, b := range eds {
			if b.Ownership != Owned {
				continue
			}
			owned = append(owned, b)
			if b.EditionName != "" && !slices.Contains(names, b.EditionName) {
				names = append(names, b.EditionName)
			}
		}
		if len(owned) > 0 {
			return &CheckResult{Status: StatusOtherEdition, Books: owned, EditionNames: names}, nil
		}
	}

	if bs := pick(func(b *Book) bool { return b.Ownership == Released }); len(bs) > 0 {
		return &CheckResult{Status: StatusPreviouslyOwned, Books: bs}, nil
	}
	return &CheckResult{Status: StatusNotOwned}, nil
}

// fill は、p の空の項目を from で埋める。
func fill(p *Probe, from Probe) {
	for _, f := range []struct{ dst, src *string }{
		{&p.Title, &from.Title}, {&p.TitleReading, &from.TitleReading},
		{&p.Series, &from.Series}, {&p.Volume, &from.Volume}, {&p.FirstAuthor, &from.FirstAuthor},
	} {
		if strings.TrimSpace(*f.dst) == "" {
			*f.dst = *f.src
		}
	}
}

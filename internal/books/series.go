package books

import (
	"cmp"
	"context"
	"slices"

	"kuchiyose/internal/normalize"
)

// Series は、1 つのシリーズの持っている巻と抜けた巻(§12)。
type Series struct {
	// 整えたシリーズ名(books.series_norm)。シリーズを指すのに使う。
	Key string
	// 表に出すシリーズ名(いちばん新しく変えた本のもの)。
	Name string
	// 持っている本。数字の巻は番号の順、数字でない巻(上・下・外伝など)はその後に表記の順。
	Books []*Book
	// 持っている最大の巻。数字の巻が無ければ 0。
	OwnedMax int
	// 新刊の一覧(new_releases)で知っている最新の巻。無ければ 0。
	KnownLatest int
	// 1 巻から max(OwnedMax, KnownLatest) までの、持っていない巻。小さい順に MaxMissing 個まで。
	Missing []int
	// Missing に入れきれなかった、持っていない巻の数。
	MissingMore int
}

// SeriesSummary は、シリーズの一覧の 1 行。
type SeriesSummary struct {
	Key         string
	Name        string
	Owned       int // 持っている本の数(数字でない巻も入る)
	OwnedMax    int
	KnownLatest int
	Missing     []int
	MissingMore int
}

// MaxMissing は、1 つのシリーズで並びとして返す抜けた巻の数の上限。超えた分は数(MissingMore)だけ返す。
// 巻の番号は normalize.MaxVolumeNumber(9999)までなので、上限が無くても 1 シリーズ 1 万個で止まるが、
// AllSeries ではシリーズの数だけ積み上がるので、画面に並べて意味のある数(数百)で切る。
const MaxMissing = 300

// knownLatest は、新刊の一覧から、整えたシリーズ名ごとの最新の巻の番号を返す。
// 答え(未回答・入れた・入れない)にかかわらず、見つけた巻は知っている巻とする。
func (s *Store) knownLatest(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT series, volume FROM new_releases WHERE series <> '' AND volume <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	latest := map[string]int{}
	for rows.Next() {
		var series, volume string
		if err := rows.Scan(&series, &volume); err != nil {
			return nil, err
		}
		key := normalize.SeriesKey(series)
		if n, ok := normalize.VolumeNumber(volume); ok && key != "" && n > latest[key] {
			latest[key] = n
		}
	}
	return latest, rows.Err()
}

// missingVolumes は、1 巻から upTo までのうち owned に無い巻を、小さい順に MaxMissing 個まで返す。
// more は、入れきれなかった巻の数。数えるのに並びは作らない。
func missingVolumes(owned map[int]bool, upTo int) (m []int, more int) {
	for i := 1; i <= upTo; i++ {
		if owned[i] {
			continue
		}
		if len(m) < MaxMissing {
			m = append(m, i)
		} else {
			more++
		}
	}
	return m, more
}

// SeriesByKey は、整えたシリーズ名 key のシリーズを返す(§12)。持っている本が無ければ ErrNotFound。
func (s *Store) SeriesByKey(ctx context.Context, key string) (*Series, error) {
	if key == "" {
		return nil, ErrNotFound
	}
	bs, err := queryBooks(ctx, s.db, `SELECT `+bookColumns+` FROM books b
WHERE b.series_norm = ? AND b.ownership = 'owned'`, key)
	if err != nil {
		return nil, err
	}
	if len(bs) == 0 {
		return nil, ErrNotFound
	}
	latest, err := s.knownLatest(ctx)
	if err != nil {
		return nil, err
	}
	sortVolumes(bs)
	sr := &Series{Key: key, Name: newest(bs).Series, Books: bs, KnownLatest: latest[key]}
	owned := map[int]bool{}
	for _, b := range bs {
		if b.VolumeNumber != nil {
			owned[*b.VolumeNumber] = true
			sr.OwnedMax = max(sr.OwnedMax, *b.VolumeNumber)
		}
	}
	sr.Missing, sr.MissingMore = missingVolumes(owned, max(sr.OwnedMax, sr.KnownLatest))
	return sr, nil
}

// AllSeries は、持っている本のあるシリーズを、表に出す名前(normalize.Search の形)の順に返す。
func (s *Store) AllSeries(ctx context.Context) ([]SeriesSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT series_norm, series, volume_number, updated_at, rowid
FROM books WHERE series_norm <> '' AND ownership = 'owned'
ORDER BY series_norm, updated_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type acc struct {
		sum   SeriesSummary
		owned map[int]bool
	}
	var order []string
	byKey := map[string]*acc{}
	for rows.Next() {
		var key, name, updated string
		var vol *int64
		var rowid int64
		if err := rows.Scan(&key, &name, &vol, &updated, &rowid); err != nil {
			return nil, err
		}
		a := byKey[key]
		if a == nil {
			a = &acc{sum: SeriesSummary{Key: key}, owned: map[int]bool{}}
			byKey[key] = a
			order = append(order, key)
		}
		a.sum.Name = name // 新しく変えた順に読むので、最後のものが残る
		a.sum.Owned++
		if vol != nil {
			n := int(*vol)
			a.owned[n] = true
			a.sum.OwnedMax = max(a.sum.OwnedMax, n)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	latest, err := s.knownLatest(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SeriesSummary, 0, len(order))
	for _, k := range order {
		a := byKey[k]
		a.sum.KnownLatest = latest[k]
		a.sum.Missing, a.sum.MissingMore = missingVolumes(a.owned, max(a.sum.OwnedMax, a.sum.KnownLatest))
		out = append(out, a.sum)
	}
	slices.SortStableFunc(out, func(x, y SeriesSummary) int {
		return cmp.Compare(normalize.Search(x.Name), normalize.Search(y.Name))
	})
	return out, nil
}

// SeriesLatest は、1 つのシリーズの「知っている最新の巻」(§12。APK の写しの抜けた巻の計算に使う)。
type SeriesLatest struct {
	// 整えたシリーズ名(books.series_norm。写しの本の series_norm と同じ形)。
	Key string `json:"series_norm"`
	// 新刊の一覧(new_releases)で知っている最新の巻(1 以上)。
	KnownLatest int `json:"known_latest"`
}

// KnownLatestBySeries は、持っている本のあるシリーズのうち、知っている最新の巻があるものを、Key の順に返す。
// 値は AllSeries・SeriesByKey の KnownLatest と同じ(同じ knownLatest から作る)。
// 持っている本の無いシリーズは、Web のシリーズの一覧にも出ないので入れない。
func (s *Store) KnownLatestBySeries(ctx context.Context) ([]SeriesLatest, error) {
	latest, err := s.knownLatest(ctx)
	if err != nil {
		return nil, err
	}
	out := []SeriesLatest{}
	if len(latest) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT series_norm FROM books
WHERE series_norm <> '' AND ownership = 'owned' ORDER BY series_norm`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if n := latest[key]; n > 0 {
			out = append(out, SeriesLatest{Key: key, KnownLatest: n})
		}
	}
	return out, rows.Err()
}

// sortVolumes は、数字の巻を番号の順に、数字でない巻をその後に表記の順に並べる。
func sortVolumes(bs []*Book) {
	slices.SortStableFunc(bs, func(x, y *Book) int {
		switch {
		case x.VolumeNumber != nil && y.VolumeNumber != nil:
			if c := cmp.Compare(*x.VolumeNumber, *y.VolumeNumber); c != 0 {
				return c
			}
		case x.VolumeNumber != nil:
			return -1
		case y.VolumeNumber != nil:
			return 1
		default:
			if c := cmp.Compare(normalize.Search(x.Volume), normalize.Search(y.Volume)); c != 0 {
				return c
			}
		}
		return x.CreatedAt.Compare(y.CreatedAt)
	})
}

// newest は、いちばん新しく変えた本を返す。
func newest(bs []*Book) *Book {
	n := bs[0]
	for _, b := range bs[1:] {
		if b.UpdatedAt.After(n.UpdatedAt) {
			n = b
		}
	}
	return n
}

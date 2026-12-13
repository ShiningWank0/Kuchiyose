// Package refresh は、毎日の引き直し(仕様書 §7)と新刊探し(§15)を行う。
//
// 毎日 1 回、設定の時刻(既定 4:00、サーバーの時刻帯で読む)に、次を順に行う:
//
//  1. 引き直しの対象の本(books.RefreshTargets)を、1 冊ずつ情報源に問い合わせて本に書く。
//  2. 持っているシリーズの、持っている最大の巻より後の巻を NDL で探し、新刊の一覧に入れる。
//
// どちらも 1 回の実行で扱う数に上限があり、長く扱っていないものから順に回る。
// 1 冊・1 シリーズの失敗は記録して次へ進む。ctx が終われば、問い合わせの途中でもすぐ止まる。
package refresh

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/covers"
	"kuchiyose/internal/normalize"
	"kuchiyose/internal/sources"
)

// 1 回の実行で扱う数の上限。
const (
	// MaxBooksPerRun は、1 回に引き直す本の数。1 冊に NDL(2 秒)と openBD(1 秒)の間隔がかかるので、
	// 200 冊でおよそ 10 分。対象がこれより多い日は、残りを次の日以降に回す(長く試していない本から引く)。
	MaxBooksPerRun = 200
	// MaxSeriesPerRun は、1 回に新刊を探すシリーズの数。1 シリーズに NDL の 1 回(2 秒)なので、100 個でおよそ 3〜4 分。
	MaxSeriesPerRun = 100
)

// 設定。
const (
	// SettingTime は、引き直しの時刻の設定の鍵(settings.key)。値は "HH:MM"(24 時間、サーバーの時刻帯)。
	SettingTime = "refresh_time"
	// DefaultTime は、設定が無いときの時刻(§7)。
	DefaultTime = "04:00"
)

// maxSleep は、次の実行まで待つときに、一度に眠る時間の上限。
// 時計の合わせ直しや夏時間の切り替わりがあっても、この間隔で次の時刻を計算し直す。
const maxSleep = time.Hour

// Source は、情報源への問い合わせ。*sources.Client が満たす(テストでは偽物に差し替える)。
type Source interface {
	LookupISBN(ctx context.Context, code string) (*sources.ISBNLookup, error)
	SearchNewVolumes(ctx context.Context, title string, fromYear int) sources.Result
}

// CoverFetcher は、表紙の URL から、書き直した JPEG を取ってくる。*covers.Fetcher が満たす。
type CoverFetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, error)
}

// coverQueueSize は、登録のときに頼まれた、表紙を取る本を待たせておく数の上限。
// あふれた本は取らずに捨てる(表紙の無い本は毎日の引き直しの対象なので、後で取る)。
const coverQueueSize = 64

// Options は、Refresher の設定。
type Options struct {
	Store  *books.Store
	Source Source
	// Covers は、表紙を取ってくるもの。nil なら表紙を取らない(表紙の無い本も引き直しの対象にしない)。
	// 表紙を書くので、Store には WithCoverDir でフォルダーを決めておくこと。
	Covers CoverFetcher
	Logger *slog.Logger
	// Now は、時刻を返す関数(テスト用)。nil なら time.Now。
	Now func() time.Time
	// Location は、設定の時刻を読む時刻帯。nil なら time.Local(サーバーの時刻帯。コンテナでは環境変数 TZ)。
	Location *time.Location
}

// Refresher は、毎日の引き直しと新刊探し。
type Refresher struct {
	store  *books.Store
	src    Source
	covers CoverFetcher
	log    *slog.Logger
	now    func() time.Time
	loc    *time.Location
	// newTimer は、待つためのタイマーを作る(テスト用に差し替える)。
	newTimer func(time.Duration) (<-chan time.Time, func() bool)

	running sync.Mutex    // 実行は同時に 1 つだけ
	wake    chan struct{} // 設定が変わったら、次の時刻を計算し直す
	coverQ  chan coverJob // 登録のときに頼まれた、表紙を取る本(QueueCover)
}

type coverJob struct {
	id   string
	urls []string
}

// New は、Refresher を作る。
func New(o Options) *Refresher {
	r := &Refresher{store: o.Store, src: o.Source, covers: o.Covers, log: o.Logger, now: o.Now, loc: o.Location,
		wake: make(chan struct{}, 1), coverQ: make(chan coverJob, coverQueueSize)}
	if r.log == nil {
		r.log = slog.Default()
	}
	if r.now == nil {
		r.now = time.Now
	}
	if r.loc == nil {
		r.loc = time.Local
	}
	r.newTimer = func(d time.Duration) (<-chan time.Time, func() bool) {
		t := time.NewTimer(d)
		return t.C, t.Stop
	}
	return r
}

// ErrRunning は、実行中にもう 1 つ始めようとしたこと。
var ErrRunning = errors.New("refresh: already running")

// ErrNoISBN は、ISBN の無い本を引き直そうとしたこと。
var ErrNoISBN = errors.New("refresh: book has no ISBN")

// Report は、1 回の実行の結果。
type Report struct {
	Started  time.Time
	Finished time.Time
	// 引き直した本の数と、その結果ごとの数。
	Books    int
	Found    int
	NotFound int
	Failed   int
	// 新刊を探したシリーズの数・失敗した数・新刊の一覧に入れた本の数。
	Series       int
	SeriesFailed int
	NewReleases  int
	// 消した、送られた操作の記録と消した本の印の数(§17.6: 180 日たったもの)。
	PurgedOperations int
	PurgedTombstones int
	// ctx が終わって途中で止まったとき true。
	Stopped bool
}

// RunOnce は、引き直しと新刊探しを 1 回行う。実行中なら ErrRunning。
// 1 冊・1 シリーズの失敗では止めない。ctx が終われば止め、そこまでの結果と ctx の error を返す。
func (r *Refresher) RunOnce(ctx context.Context) (*Report, error) {
	if !r.running.TryLock() {
		return nil, ErrRunning
	}
	defer r.running.Unlock()

	rep := &Report{Started: r.now()}
	defer func() { rep.Finished = r.now() }()

	// どの本も指していない表紙のファイル(消し損ねたもの)を消す。
	if n, err := r.store.SweepCovers(ctx); err != nil {
		r.log.Warn("refresh: sweep covers", "err", err)
	} else if n > 0 {
		r.log.Info("refresh: removed unused cover files", "files", n)
	}

	// 180 日たった送受信の記録を消す(§17.6)。1 回に消す数には上限があり、残りは次の回に消す。
	if pr, err := r.store.PurgeSyncRecords(ctx, rep.Started); err != nil {
		r.log.Warn("refresh: purge sync records", "err", err)
	} else {
		rep.PurgedOperations, rep.PurgedTombstones = pr.Operations, pr.Tombstones
		if pr.Operations > 0 || pr.Tombstones > 0 {
			r.log.Info("refresh: purged old sync records", "operations", pr.Operations, "tombstones", pr.Tombstones, "more", pr.More)
		}
	}

	targets, err := r.store.RefreshTargets(ctx, rep.Started,
		books.TargetOptions{Limit: MaxBooksPerRun, IncludeNoCover: r.covers != nil})
	if err != nil {
		return rep, r.stopped(ctx, rep, err)
	}
	for _, t := range targets {
		if ctx.Err() != nil {
			return rep, r.stopped(ctx, rep, ctx.Err())
		}
		outcome, err := r.refresh(ctx, t.ID, t.ISBN, false)
		if ctx.Err() != nil {
			return rep, r.stopped(ctx, rep, ctx.Err())
		}
		rep.Books++
		switch outcome {
		case sources.Found:
			rep.Found++
		case sources.NotFound:
			rep.NotFound++
		default:
			rep.Failed++
			r.log.Warn("refresh: book failed", "book", t.ID, "reason", t.Reason, "err", err)
		}
	}

	if err := r.searchNewReleases(ctx, rep); err != nil {
		return rep, r.stopped(ctx, rep, err)
	}
	r.log.Info("refresh: done", "books", rep.Books, "found", rep.Found, "not_found", rep.NotFound,
		"failed", rep.Failed, "series", rep.Series, "series_failed", rep.SeriesFailed, "new_releases", rep.NewReleases)
	return rep, nil
}

func (r *Refresher) stopped(ctx context.Context, rep *Report, err error) error {
	if ctx.Err() != nil {
		rep.Stopped = true
		return ctx.Err()
	}
	return err
}

// RefreshBook は、本 id を今すぐ引き直す(本の画面の「今すぐ引き直す」、§7)。
// 情報待ちのまま日数を過ぎて毎日の引き直しを止めた本も引ける。毎日の実行と同時に呼んでもよい
// (情報源ごとの間隔は sources.Client が守る)。ISBN の無い本は ErrNoISBN、本が無ければ books.ErrNotFound。
// 返す Outcome は、どこかで見つかったか(Found)・どこにも無かったか(NotFound)・全部の情報源で失敗したか(Failed)。
func (r *Refresher) RefreshBook(ctx context.Context, id string) (*books.Book, sources.Outcome, error) {
	b, err := r.store.Get(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if b.ISBN == "" {
		return b, "", ErrNoISBN
	}
	outcome, ferr := r.refresh(ctx, id, b.ISBN, true)
	if ctx.Err() != nil {
		return b, "", ctx.Err()
	}
	nb, err := r.store.Get(ctx, id)
	if err != nil {
		return nil, outcome, err
	}
	if outcome == sources.Failed {
		return nb, outcome, ferr
	}
	return nb, outcome, nil
}

// refresh は、1 冊を情報源に問い合わせ、結果を保存して本に書き、試した記録を残す。
// 表紙が無ければ表紙も取る。queueCover なら取るのを QueueCover に頼んで待たない(画面の操作から呼ぶとき)。
// ctx が終わったときは記録しない(次の実行で、また長く試していない本として引く)。
func (r *Refresher) refresh(ctx context.Context, id, code string, queueCover bool) (sources.Outcome, error) {
	l, err := r.src.LookupISBN(ctx, code)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	outcome, cause := sources.Failed, err
	if err == nil {
		for _, res := range l.Results {
			if err := r.store.SaveSourceResult(ctx, res); err != nil {
				r.log.Warn("refresh: save source result", "book", id, "source", res.Source, "err", err)
			}
		}
		outcome, cause = summarize(l)
		if outcome == sources.Found {
			if _, err := r.store.ApplyFetched(ctx, id, l.Record); err != nil {
				outcome, cause = sources.Failed, err
			}
		}
		// 書誌が見つからなくても、表紙の候補(Open Library の ISBN の表紙)はある。
		if queueCover {
			r.QueueCover(id, l.CoverURLs)
		} else {
			r.fetchCover(ctx, id, l.CoverURLs)
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	errText := ""
	if cause != nil {
		errText = cause.Error()
	}
	if err := r.store.RecordRefresh(ctx, id, outcome, errText); err != nil {
		return sources.Failed, errors.Join(cause, err)
	}
	return outcome, cause
}

// fetchCover は、表紙の無い本 id に、候補の URL を順に試して、最初に取れた表紙を付ける(§5.2・§7)。
// 表紙が既にある本(自分で撮った表紙も、前に取った表紙も)には何もしない。失敗は記録に残すだけで、引き直しの結果にしない。
func (r *Refresher) fetchCover(ctx context.Context, id string, urls []string) {
	if r.covers == nil || len(urls) == 0 {
		return
	}
	b, err := r.store.Get(ctx, id)
	if err != nil || b.CoverPath != "" {
		return
	}
	for _, u := range urls {
		if ctx.Err() != nil {
			return
		}
		data, err := r.covers.Fetch(ctx, u)
		if err != nil {
			if !errors.Is(err, covers.ErrNotFound) && ctx.Err() == nil {
				r.log.Warn("refresh: fetch cover", "book", id, "source", covers.SourceOf(u), "err", err)
			}
			continue
		}
		_, err = r.store.SetCover(ctx, id, data, covers.SourceOf(u))
		switch {
		case err == nil:
			r.log.Info("refresh: cover added", "book", id, "source", covers.SourceOf(u))
			return
		case errors.Is(err, books.ErrHasCover), errors.Is(err, books.ErrNotFound):
			return // その間に表紙が付いたか、本が消された
		default:
			r.log.Warn("refresh: save cover", "book", id, "err", err)
			return
		}
	}
}

// QueueCover は、登録したばかりの本 id の表紙を、候補の URL urls から取るよう頼む(§8 の 2)。待たずに返す。
// 取るのは Run の中の 1 つのゴルーチンで、順に 1 冊ずつ。待たせる数が coverQueueSize を超えたら捨てる
// (表紙の無い本は毎日の引き直しで取るので、失われない)。
func (r *Refresher) QueueCover(id string, urls []string) {
	if r.covers == nil || len(urls) == 0 {
		return
	}
	select {
	case r.coverQ <- coverJob{id: id, urls: urls}:
	default:
		r.log.Warn("refresh: cover queue is full; the daily refresh will fetch it", "book", id)
	}
}

// coverWorker は、ctx が終わるまで、頼まれた表紙を取る。
func (r *Refresher) coverWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-r.coverQ:
			r.fetchCover(ctx, j.id, j.urls)
		}
	}
}

// summarize は、情報源ごとの結果から、本としての結果を決める。どこかで見つかれば Found、
// 全部の情報源で失敗すれば Failed(わけをつなげて返す)、それ以外は NotFound。
func summarize(l *sources.ISBNLookup) (sources.Outcome, error) {
	if l.Found() {
		return sources.Found, nil
	}
	var errs []error
	for _, res := range l.Results {
		if res.Outcome != sources.Failed {
			return sources.NotFound, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", res.Source, res.Err))
	}
	if len(errs) == 0 {
		return sources.NotFound, nil
	}
	return sources.Failed, errors.Join(errs...)
}

// searchNewReleases は、持っているシリーズの新刊を探す(§15)。
// 去年以降に出た本を NDL で探し、シリーズ名が同じで、持っている最大の巻より大きい巻を新刊の一覧に入れる。
func (r *Refresher) searchNewReleases(ctx context.Context, rep *Report) error {
	series, err := r.store.SeriesToSearch(ctx, MaxSeriesPerRun)
	if err != nil {
		return err
	}
	fromYear := r.now().In(r.loc).Year() - 1
	for _, sr := range series {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res := r.src.SearchNewVolumes(ctx, sr.Name, fromYear)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rep.Series++
		if res.Outcome == sources.Failed {
			rep.SeriesFailed++
			r.log.Warn("refresh: series search failed", "series", sr.Key, "err", res.Err)
		}
		for _, rec := range res.Records {
			n, ok := normalize.VolumeNumber(rec.Volume)
			if !ok || n <= sr.OwnedMax || normalize.SeriesKey(rec.Series) != sr.Key {
				continue
			}
			added, err := r.store.AddNewRelease(ctx, books.NewRelease{
				ISBN: rec.ISBN, Title: rec.Title, Series: rec.Series, Volume: rec.Volume, ReleaseDate: rec.ReleaseDate,
			})
			if err != nil {
				r.log.Warn("refresh: add new release", "series", sr.Key, "volume", rec.Volume, "err", err)
				continue
			}
			if added {
				rep.NewReleases++
			}
		}
		errText := ""
		if res.Err != nil {
			errText = res.Err.Error()
		}
		if err := r.store.RecordSeriesSearch(ctx, sr.Key, res.Outcome, errText); err != nil {
			r.log.Warn("refresh: record series search", "series", sr.Key, "err", err)
		}
	}
	return nil
}

// --- 毎日の時刻 ---

// ParseTime は、"HH:MM"(24 時間)を時と分にする。
func ParseTime(s string) (hour, minute int, err error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if ok && len(h) >= 1 && len(h) <= 2 && len(m) == 2 {
		hour, err1 := strconv.Atoi(h)
		minute, err2 := strconv.Atoi(m)
		if err1 == nil && err2 == nil && hour >= 0 && hour <= 23 && minute >= 0 && minute <= 59 {
			return hour, minute, nil
		}
	}
	return 0, 0, fmt.Errorf("refresh: bad time %q (want HH:MM)", s)
}

// Time は、設定の引き直しの時刻を "HH:MM" で返す。設定が無いか読めなければ DefaultTime。
func (r *Refresher) Time(ctx context.Context) (string, error) {
	v, ok, err := r.store.Setting(ctx, SettingTime)
	if err != nil {
		return "", err
	}
	if !ok {
		return DefaultTime, nil
	}
	h, m, err := ParseTime(v)
	if err != nil {
		r.log.Warn("refresh: bad time setting; using the default", "value", v, "default", DefaultTime)
		return DefaultTime, nil
	}
	return fmt.Sprintf("%02d:%02d", h, m), nil
}

// SetTime は、引き直しの時刻を "HH:MM" で設定し、次の実行の時刻を計算し直させる(設定の画面から使う)。
func (r *Refresher) SetTime(ctx context.Context, hhmm string) error {
	h, m, err := ParseTime(hhmm)
	if err != nil {
		return errors.Join(books.ErrInvalid, err)
	}
	if err := r.store.SetSetting(ctx, SettingTime, fmt.Sprintf("%02d:%02d", h, m)); err != nil {
		return err
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return nil
}

// NextRun は、now より後で、時刻帯 loc の hour:minute になる最初の時刻を返す。
func NextRun(now time.Time, hour, minute int, loc *time.Location) time.Time {
	n := now.In(loc)
	t := time.Date(n.Year(), n.Month(), n.Day(), hour, minute, 0, 0, loc)
	if !t.After(n) {
		t = time.Date(n.Year(), n.Month(), n.Day()+1, hour, minute, 0, 0, loc)
	}
	return t
}

// Run は、ctx が終わるまで、毎日設定の時刻に RunOnce を行う。起動したときに過ぎた時刻の分は行わない。
// 登録のときに頼まれた表紙(QueueCover)も、ここで始めるゴルーチンで取る。返るのは、それが終わってから。
func (r *Refresher) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { r.coverWorker(ctx) })
	defer wg.Wait()
	for {
		hhmm, err := r.Time(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			r.log.Error("refresh: read time setting", "err", err)
			hhmm = DefaultTime
		}
		h, m, _ := ParseTime(hhmm)
		at := NextRun(r.now(), h, m, r.loc)
		d := min(at.Sub(r.now()), maxSleep)
		c, stop := r.newTimer(d)
		select {
		case <-ctx.Done():
			stop()
			return
		case <-r.wake:
			stop()
			continue
		case <-c:
		}
		if r.now().Before(at) {
			continue // maxSleep で起きただけ。時刻を計算し直す。
		}
		if _, err := r.RunOnce(ctx); err != nil && ctx.Err() == nil {
			r.log.Error("refresh: run", "err", err)
		}
	}
}

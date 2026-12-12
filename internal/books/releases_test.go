package books

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
)

func releaseTitles(rs []ListedRelease) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Title)
	}
	return out
}

func mustAddRelease(t *testing.T, s *Store, nr NewRelease) {
	t.Helper()
	if ok, err := s.AddNewRelease(ctx, nr); err != nil || !ok {
		t.Fatalf("AddNewRelease(%+v) = %v, %v", nr, ok, err)
	}
}

func TestNewReleaseAnswers(t *testing.T) {
	s := newStore(t)
	mustAddRelease(t, s, NewRelease{Title: "見本 3", Series: "見本", Volume: "3", ReleaseDate: "2027-03"})
	mustAddRelease(t, s, NewRelease{Title: "見本 2", Series: "見本", Volume: "2", ReleaseDate: "2027-01-15"})
	mustAddRelease(t, s, NewRelease{ISBN: code(t, "978400000901"), Title: "日付の無い本"})

	page, err := s.NewReleases(ctx, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	list := page.Releases
	// 発売日の早い順。発売日の無いものは後。
	if got, want := releaseTitles(list), []string{"見本 2", "見本 3", "日付の無い本"}; !slices.Equal(got, want) {
		t.Fatalf("unanswered = %v, want %v", got, want)
	}
	if n, err := s.UnansweredReleases(ctx); err != nil || n != 3 {
		t.Fatalf("UnansweredReleases = %d, %v", n, err)
	}
	vol2, vol3, noDate := list[0], list[1], list[2]

	// 入れない。
	if err := s.DeclineRelease(ctx, vol3.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeclineRelease(ctx, vol3.ID); !errors.Is(err, ErrExists) {
		t.Errorf("decline twice: %v", err)
	}
	if err := s.DeclineRelease(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("decline missing: %v", err)
	}

	// 買う予定に入れる。シリーズ・巻・発売日がそのまま入り、ISBN が無いので「確定」。
	b, err := s.AddReleaseToWanted(ctx, vol2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Ownership != Wanted || b.Series != "見本" || b.Volume != "2" || b.ReleaseDate != "2027-01-15" ||
		!b.FormatPaper || b.FormatEbook || b.InfoStatus != Confirmed {
		t.Errorf("added book = %+v", b)
	}
	if _, err := s.AddReleaseToWanted(ctx, vol2.ID); !errors.Is(err, ErrExists) {
		t.Errorf("add twice: %v", err)
	}
	if _, err := s.AddReleaseToWanted(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("add missing: %v", err)
	}
	// ISBN があれば「情報待ち」。
	nb, err := s.AddReleaseToWanted(ctx, noDate.ID)
	if err != nil {
		t.Fatal(err)
	}
	if nb.ISBN != code(t, "978400000901") || nb.InfoStatus != Pending {
		t.Errorf("added book with ISBN = %+v", nb)
	}

	if n, _ := s.UnansweredReleases(ctx); n != 0 {
		t.Errorf("unanswered after answering = %d", n)
	}
	// 答えた新刊は、答えた日時の新しい順。
	ap, err := s.NewReleases(ctx, true, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	answered := ap.Releases
	if got, want := releaseTitles(answered), []string{"日付の無い本", "見本 2", "見本 3"}; !slices.Equal(got, want) {
		t.Fatalf("answered = %v, want %v", got, want)
	}
	if answered[1].Answer != ReleaseAdded || answered[1].BookID != b.ID || answered[1].AnsweredAt.IsZero() ||
		answered[2].Answer != ReleaseDeclined || answered[2].BookID != "" {
		t.Errorf("answered rows = %+v", answered)
	}

	// 「入れない」にした本を、後から入れ直す。
	if _, err := s.AddReleaseToWanted(ctx, vol3.ID); err != nil {
		t.Fatal(err)
	}
	ap, _ = s.NewReleases(ctx, true, 0, 0)
	answered = ap.Releases
	if answered[0].Title != "見本 3" || answered[0].Answer != ReleaseAdded {
		t.Errorf("re-added row = %+v", answered[0])
	}

	// 答えた本は、もう一度は入らない。
	if ok, err := s.AddNewRelease(ctx, NewRelease{Title: "見本 3", Series: "見本", Volume: "3"}); err != nil || ok {
		t.Errorf("AddNewRelease after answer = %v, %v", ok, err)
	}
}

func TestNewReleasesPages(t *testing.T) {
	s := newStore(t)
	n := MaxLimit + 5
	for i := 1; i <= n; i++ {
		mustAddRelease(t, s, NewRelease{Title: "見本 " + strconv.Itoa(i), Series: "見本", Volume: strconv.Itoa(i),
			ReleaseDate: fmt.Sprintf("2027-%02d", (i-1)/20+1)})
	}
	// 上限より多い行があっても、1 ページの数だけ返す。全部の数は Total。
	page, err := s.NewReleases(ctx, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Releases) != DefaultLimit || page.Total != n {
		t.Errorf("default page: %d rows, total %d", len(page.Releases), page.Total)
	}
	if page, _ := s.NewReleases(ctx, false, MaxLimit*10, 0); len(page.Releases) != MaxLimit {
		t.Errorf("limit is not capped: %d rows", len(page.Releases))
	}
	// 続きのページ。
	last, err := s.NewReleases(ctx, false, DefaultLimit, n-3)
	if err != nil || len(last.Releases) != 3 || last.Releases[2].Title != "見本 "+strconv.Itoa(n) {
		t.Errorf("last page = %+v, %v", last, err)
	}
	// 答えた新刊も同じに切る。
	for _, r := range page.Releases {
		if err := s.DeclineRelease(ctx, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	ap, err := s.NewReleases(ctx, true, 10, 0)
	if err != nil || len(ap.Releases) != 10 || ap.Total != DefaultLimit {
		t.Errorf("answered page: %+v, %v", ap, err)
	}
	if c, _ := s.UnansweredReleases(ctx); c != n-DefaultLimit {
		t.Errorf("unanswered = %d", c)
	}
}

package books

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"
)

// coverStore は、表紙のフォルダーを決めた Store と、そのフォルダーを返す。
func coverStore(t *testing.T) (*Store, string) {
	t.Helper()
	s := newStore(t)
	dir := t.TempDir()
	s.WithCoverDir(dir)
	return s, filepath.Join(dir, CoverDirName)
}

// coverFiles は、表紙のフォルダーのファイルの名前を返す。
func coverFiles(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

var coverURLRe = regexp.MustCompile(`^/covers/[0-9a-f-]{36}\?v=[0-9a-f]{16}$`)

func TestSetCover(t *testing.T) {
	s, dir := coverStore(t)
	b := mustAdd(t, s, Input{Title: "本"})
	if CoverURL(b) != "" {
		t.Fatal("cover URL without cover")
	}

	// 自動の表紙は、表紙の無い本に付く。
	got, err := s.SetCover(ctx, b.ID, []byte("auto-1"), "openbd")
	if err != nil {
		t.Fatal(err)
	}
	if got.CoverSource != "openbd" || !coverURLRe.MatchString(CoverURL(got)) {
		t.Fatalf("auto cover: source %q url %q", got.CoverSource, CoverURL(got))
	}
	autoURL := CoverURL(got)
	// 表紙があれば、自動の表紙は付けない(書いたファイルも残さない)。
	if _, err := s.SetCover(ctx, b.ID, []byte("auto-2"), "openlibrary"); !errors.Is(err, ErrHasCover) {
		t.Fatalf("second auto: %v", err)
	}
	if n := len(coverFiles(t, dir)); n != 1 {
		t.Fatalf("files = %d", n)
	}
	// 自分で撮った表紙は置き換える。前のファイルは消え、URL が変わる。
	got, err = s.SetCover(ctx, b.ID, []byte("own-1"), OwnCover)
	if err != nil {
		t.Fatal(err)
	}
	if got.CoverSource != OwnCover || CoverURL(got) == autoURL || got.Version != b.Version {
		t.Fatalf("own cover: %+v url %q", got, CoverURL(got))
	}
	if files := coverFiles(t, dir); len(files) != 1 || "covers/"+files[0] != got.CoverPath {
		t.Fatalf("files = %v, cover_path %q", files, got.CoverPath)
	}
	if mf, _ := s.ManualFields(ctx, b.ID); !slices.Contains(mf, "cover") {
		t.Fatalf("manual fields = %v", mf)
	}
	// 自分で撮った表紙は、自動では書き換えない。
	if _, err := s.SetCover(ctx, b.ID, []byte("auto-3"), "openbd"); !errors.Is(err, ErrHasCover) {
		t.Fatalf("auto over own: %v", err)
	}
	// 同じ中身を撮り直しても、ファイルは消えない。
	if _, err := s.SetCover(ctx, b.ID, []byte("own-1"), OwnCover); err != nil {
		t.Fatal(err)
	}
	f, v, err := s.OpenCover(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(data, []byte("own-1")) || CoverURL(got) != "/covers/"+b.ID+"?v="+v {
		t.Fatalf("open cover: %q v=%s", data, v)
	}

	// 無い本には付けず、ファイルも残さない。
	if _, err := s.SetCover(ctx, "00000000-0000-4000-8000-000000000000", []byte("x"), OwnCover); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing book: %v", err)
	}
	if n := len(coverFiles(t, dir)); n != 1 {
		t.Fatalf("files after missing book = %d", n)
	}
	// 本を消すと、表紙のファイルも消える。
	if err := s.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if files := coverFiles(t, dir); len(files) != 0 {
		t.Fatalf("files after delete = %v", files)
	}
	if _, _, err := s.OpenCover(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open deleted: %v", err)
	}
}

func TestCoverWithoutDir(t *testing.T) {
	s := newStore(t)
	b := mustAdd(t, s, Input{Title: "本"})
	if _, err := s.SetCover(ctx, b.ID, []byte("x"), OwnCover); !errors.Is(err, ErrNoCoverDir) {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := s.OpenCover(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open: %v", err)
	}
	if n, err := s.SweepCovers(ctx); n != 0 || err != nil {
		t.Fatalf("sweep: %d %v", n, err)
	}
}

func TestCoverVersion(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	for p, ok := range map[string]bool{
		"covers/" + id + "-0123456789abcdef.jpg":     true,
		"covers/" + id + "-0123456789abcdeF.jpg":     false,
		"covers/" + id + "-0123456789abcde.jpg":      false,
		"other/" + id + "-0123456789abcdef.jpg":      false,
		"covers/../" + id + "-0123456789abcdef.jpg":  false,
		"covers/x" + id + "-0123456789abcdef.jpg":    false,
		"covers/" + id + "-0123456789abcdef.jpg.png": false,
	} {
		if _, got := coverVersion(id, p); got != ok {
			t.Errorf("coverVersion(%q) = %v", p, got)
		}
	}
}

func TestSweepCovers(t *testing.T) {
	s, dir := coverStore(t)
	b := mustAdd(t, s, Input{Title: "本"})
	got, err := s.SetCover(ctx, b.ID, []byte("own"), OwnCover)
	if err != nil {
		t.Fatal(err)
	}
	old, fresh := filepath.Join(dir, "left-over.jpg"), filepath.Join(dir, ".tmp-123")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 時計は 2026-01-01 から進む。ファイルの時刻を、時計より十分前と、時計と同じにする。
	if err := os.Chtimes(old, time.Time{}, s.now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(fresh, time.Time{}, s.now()); err != nil {
		t.Fatal(err)
	}
	// 使っている表紙も古い時刻にして、消さないことを確かめる。
	if err := os.Chtimes(filepath.Join(dir, filepath.Base(got.CoverPath)), time.Time{}, s.now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	n, err := s.SweepCovers(ctx)
	if err != nil || n != 1 {
		t.Fatalf("sweep = %d, %v", n, err)
	}
	if files := coverFiles(t, dir); !slices.Equal(files, []string{".tmp-123", filepath.Base(got.CoverPath)}) {
		t.Fatalf("files = %v", files)
	}
}

func TestApplyCover(t *testing.T) {
	s, dir := coverStore(t)
	b := mustAdd(t, s, Input{Title: "本"})
	if _, err := s.SetCover(ctx, b.ID, []byte("auto"), "openbd"); err != nil {
		t.Fatal(err)
	}

	op := CoverOp{OpID: opID(1), BookID: b.ID, JPEG: []byte("from-apk")}
	if prev, err := s.StoredResult(ctx, op.OpID, OpCover); prev != nil || err != nil {
		t.Fatalf("stored before: %v %v", prev, err)
	}
	res, err := s.ApplyCover(ctx, op)
	if err != nil || res.Status != OpApplied || res.Book == nil || res.Book.ID != b.ID {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	cur, _ := s.Get(ctx, b.ID)
	if cur.CoverSource != OwnCover || len(coverFiles(t, dir)) != 1 {
		t.Fatalf("cover = %q files %v", cur.CoverSource, coverFiles(t, dir))
	}
	// 同じ op_id は 1 回だけ。別の画像で送り直されても、記録した結果を返して何もしない。
	again, err := s.ApplyCover(ctx, CoverOp{OpID: op.OpID, BookID: b.ID, JPEG: []byte("other")})
	if err != nil || !again.Replayed || again.Status != OpApplied {
		t.Fatalf("replay = %+v, %v", again, err)
	}
	if after, _ := s.Get(ctx, b.ID); after.CoverPath != cur.CoverPath || len(coverFiles(t, dir)) != 1 {
		t.Fatalf("replay changed the cover: %q files %v", after.CoverPath, coverFiles(t, dir))
	}
	if prev, err := s.StoredResult(ctx, op.OpID, OpCover); prev == nil || !prev.Replayed || err != nil {
		t.Fatalf("stored = %+v, %v", prev, err)
	}
	if _, err := s.StoredResult(ctx, op.OpID, OpDelete); !errors.Is(err, ErrBadOperation) {
		t.Fatalf("stored other kind: %v", err)
	}

	// 画像として使えないものは rejected を記録する。
	res, err = s.ApplyCover(ctx, CoverOp{OpID: opID(2), BookID: b.ID, Invalid: errors.New("not an image")})
	if err != nil || res.Status != OpRejected || res.Error == "" {
		t.Fatalf("rejected = %+v, %v", res, err)
	}

	// 消えた本は deleted。書いたファイルは残さない。消した本の表紙のファイルも消える。
	res, err = s.ApplyOperation(ctx, Operation{OpID: opID(3), Kind: OpDelete, BookID: b.ID, BaseVersion: cur.Version})
	if err != nil || res.Status != OpApplied {
		t.Fatalf("delete = %+v, %v", res, err)
	}
	if files := coverFiles(t, dir); len(files) != 0 {
		t.Fatalf("files after delete = %v", files)
	}
	res, err = s.ApplyCover(ctx, CoverOp{OpID: opID(4), BookID: b.ID, JPEG: []byte("late")})
	if err != nil || res.Status != OpDeleted {
		t.Fatalf("deleted = %+v, %v", res, err)
	}
	if files := coverFiles(t, dir); len(files) != 0 {
		t.Fatalf("files after deleted = %v", files)
	}

	for i, bad := range []CoverOp{
		{OpID: "x", BookID: b.ID, JPEG: []byte("a")},
		{OpID: opID(5), BookID: "x", JPEG: []byte("a")},
		{OpID: opID(5), BookID: b.ID},
	} {
		if _, err := s.ApplyCover(ctx, bad); !errors.Is(err, ErrBadOperation) {
			t.Errorf("%d: %v", i, err)
		}
	}
}

package books

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

var retentionNow = time.Date(2027, 7, 1, 12, 0, 0, 0, time.UTC)

// stampAt は、表に書く形の時刻。
func stampAt(t time.Time) string { return t.UTC().Format(timeLayout) }

func addOp(t *testing.T, s *Store, i int, at time.Time) {
	t.Helper()
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO applied_operations (op_id, kind, book_id, result, applied_at)
VALUES (?, 'add', NULL, '{}', ?)`, id, stampAt(at)); err != nil {
		t.Fatal(err)
	}
}

func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// deleteAt は、本を消し、消した印の時刻を at にする。印の変更番号を返す。
func deleteAt(t *testing.T, s *Store, id string, at time.Time) int64 {
	t.Helper()
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	var seq int64
	if err := s.db.QueryRowContext(ctx, `UPDATE book_tombstones SET deleted_at = ? WHERE id = ? RETURNING change_seq`,
		stampAt(at), id).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	return seq
}

func currentSeq(t *testing.T, s *Store) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM change_counter WHERE id = 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// 180 日の境目: ちょうど 180 日前より古いものだけを消す。
func TestPurgeSyncRecordsBoundary(t *testing.T) {
	s := newStore(t)
	edge := retentionNow.Add(-SyncRetention)
	addOp(t, s, 1, edge.Add(-time.Millisecond)) // 消す
	addOp(t, s, 2, edge)                        // ちょうど 180 日: 残す
	addOp(t, s, 3, edge.Add(time.Millisecond))  // 残す
	old := mustAdd(t, s, Input{Title: "古く消した本"})
	just := mustAdd(t, s, Input{Title: "ちょうど 180 日前に消した本"})
	oldSeq := deleteAt(t, s, old.ID, edge.Add(-time.Millisecond))
	deleteAt(t, s, just.ID, edge)

	rep, err := s.PurgeSyncRecords(ctx, retentionNow)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Operations != 1 || rep.Tombstones != 1 || rep.More {
		t.Fatalf("report = %+v", rep)
	}
	if countRows(t, s, "applied_operations") != 2 || countRows(t, s, "book_tombstones") != 1 {
		t.Fatal("wrong rows left")
	}
	if p, err := purgedSeq(ctx, s.db); err != nil || p != oldSeq {
		t.Fatalf("purged seq = %d, %v; want %d", p, err, oldSeq)
	}
	// もう一度流しても、何も消さない。覚えた番号も下がらない。
	if rep, err := s.PurgeSyncRecords(ctx, retentionNow); err != nil || rep.Operations+rep.Tombstones != 0 {
		t.Fatalf("second run = %+v, %v", rep, err)
	}
	if p, _ := purgedSeq(ctx, s.db); p != oldSeq {
		t.Fatalf("purged seq moved to %d", p)
	}
}

// 1 回に消す数には上限があり、残りは次の回に消す。
func TestPurgeSyncRecordsLimit(t *testing.T) {
	s := newStore(t)
	old := retentionNow.Add(-SyncRetention - 24*time.Hour)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range MaxPurgePerRun + 10 {
		at := stampAt(old.Add(time.Duration(i) * time.Millisecond))
		if _, err := tx.ExecContext(ctx, `INSERT INTO applied_operations (op_id, kind, result, applied_at) VALUES (?, 'add', '{}', ?)`,
			fmt.Sprintf("00000000-0000-4000-8000-%012d", i), at); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO book_tombstones (id, deleted_at, change_seq) VALUES (?, ?, ?)`,
			fmt.Sprintf("00000000-0000-4000-9000-%012d", i), at, i+1); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	rep, err := s.PurgeSyncRecords(ctx, retentionNow)
	if err != nil || rep.Operations != MaxPurgePerRun || rep.Tombstones != MaxPurgePerRun || !rep.More {
		t.Fatalf("first run = %+v, %v", rep, err)
	}
	// 古いもの(変更番号の小さいもの)から消す。
	if p, _ := purgedSeq(ctx, s.db); p != MaxPurgePerRun {
		t.Fatalf("purged seq = %d", p)
	}
	rep, err = s.PurgeSyncRecords(ctx, retentionNow)
	if err != nil || rep.Operations != 10 || rep.Tombstones != 10 || rep.More {
		t.Fatalf("second run = %+v, %v", rep, err)
	}
	if p, _ := purgedSeq(ctx, s.db); p != MaxPurgePerRun+10 {
		t.Fatalf("purged seq = %d", p)
	}
}

// 消した印の範囲にかかる変更番号から取り直そうとすると、全部の取り直しに切り替え、Reset を返す。
func TestChangesResetAfterPurge(t *testing.T) {
	s := newStore(t)
	a := mustAdd(t, s, Input{Title: "残る本"})
	gone := mustAdd(t, s, Input{Title: "消す本"})
	since := currentSeq(t, s) // APK が最後に取り直した番号
	seq := deleteAt(t, s, gone.ID, retentionNow.Add(-SyncRetention-time.Hour))
	b := mustAdd(t, s, Input{Title: "後で足した本"})

	// 消す前は、ふつうの差分で消えた本を返す。
	ch, err := s.Changes(ctx, StartCursor(since), DefaultChangesLimit)
	if err != nil || ch.Reset || !slices.Equal(ch.Removed, []string{gone.ID}) {
		t.Fatalf("before purge = %+v, %v", ch, err)
	}

	if _, err := s.PurgeSyncRecords(ctx, retentionNow); err != nil {
		t.Fatal(err)
	}
	for name, from := range map[string]Cursor{
		"since":        StartCursor(since),
		"since 1":      StartCursor(1),
		"delta cursor": {Seq: since, ID: a.ID},
	} {
		ch, err := s.Changes(ctx, from, DefaultChangesLimit)
		if err != nil {
			t.Fatal(err)
		}
		if !ch.Reset || len(ch.Removed) != 0 || !slices.Equal(ids(ch.Books), sorted([]string{a.ID, b.ID})) {
			t.Errorf("%s: %+v", name, ch)
		}
	}
	// 続きの頁は、全部の取り直しの続きなので Reset にならない。
	ch, err = s.Changes(ctx, StartCursor(since), 1)
	if err != nil || !ch.Reset || !ch.HasMore {
		t.Fatalf("first page = %+v, %v", ch, err)
	}
	next, _ := ParseCursor(ch.Next)
	if ch, err := s.Changes(ctx, next, 1); err != nil || ch.Reset || len(ch.Books) != 1 {
		t.Fatalf("second page = %+v, %v", ch, err)
	}

	// 消した印より後から取り直す APK・最初の 1 回は、Reset にならない。
	for name, from := range map[string]Cursor{
		"since = purged": StartCursor(seq),
		"latest":         StartCursor(currentSeq(t, s)),
		"first":          StartCursor(0),
		"full cursor":    {Full: true, Seq: 1, ID: a.ID},
	} {
		if ch, err := s.Changes(ctx, from, DefaultChangesLimit); err != nil || ch.Reset {
			t.Errorf("%s: %+v, %v", name, ch, err)
		}
	}
}

// 最後の変更が消した印だけだったときも、全部の取り直しの後に返す番号で、次は Reset にならない。
func TestChangesResetDoesNotRepeat(t *testing.T) {
	s := newStore(t)
	mustAdd(t, s, Input{Title: "残る本"})
	gone := mustAdd(t, s, Input{Title: "消す本"})
	seq := deleteAt(t, s, gone.ID, retentionNow.Add(-SyncRetention-time.Hour))
	if _, err := s.PurgeSyncRecords(ctx, retentionNow); err != nil {
		t.Fatal(err)
	}
	for _, from := range []Cursor{StartCursor(0), StartCursor(1)} {
		ch, err := s.Changes(ctx, from, DefaultChangesLimit)
		if err != nil || ch.ChangeSeq == nil || *ch.ChangeSeq != seq {
			t.Fatalf("from %+v: %+v, %v", from, ch, err)
		}
		if next, err := s.Changes(ctx, StartCursor(*ch.ChangeSeq), DefaultChangesLimit); err != nil || next.Reset {
			t.Fatalf("next: %+v, %v", next, err)
		}
	}
}

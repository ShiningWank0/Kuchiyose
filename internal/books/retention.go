package books

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// 送受信の記録の保持(§17.6)。
//
// サーバーは、送られた操作の記録(applied_operations: 同じ操作を 2 回反映しないためのもの)と、
// 消した本の印(book_tombstones)を、SyncRetention たったら消す。
// 消した印の変更番号の最大を設定 settingPurgedSeq に覚え、それより前の変更番号から取り直そうとする APK には、
// 手元の写しを全部取り直させる(Changes の Reset)。消した印の分の「消す本」を、もう返せないため。

const (
	// SyncRetention は、送られた操作の記録と消した本の印を残す長さ。
	SyncRetention = 180 * 24 * time.Hour
	// MaxPurgePerRun は、1 回(毎日の引き直しの 1 回)に消す数の上限。表ごとに数える。
	// 残りは次の回に消す。1 日に 5,000 を超えて溜まることは、1 人で使うアプリでは考えにくい。
	MaxPurgePerRun = 5000
	// purgeBatch は、1 つの取引で消す数。書き込みの鍵を長く持たないよう、小分けにする。
	purgeBatch = 500
	// settingPurgedSeq は、消した印の変更番号の最大を覚える設定の鍵。
	settingPurgedSeq = "sync_tombstones_purged_seq"
)

// PurgeReport は、PurgeSyncRecords で消した数。
type PurgeReport struct {
	Operations int
	Tombstones int
	// More は、上限に届いて、消すものがまだ残っているかもしれないこと(次の回に消す)。
	More bool
}

// PurgeSyncRecords は、now から SyncRetention より前の、送られた操作の記録と消した本の印を、
// それぞれ MaxPurgePerRun まで、古いものから消す。
func (s *Store) PurgeSyncRecords(ctx context.Context, now time.Time) (*PurgeReport, error) {
	cutoff := now.UTC().Add(-SyncRetention).Format(timeLayout)
	rep := &PurgeReport{}
	for rep.Operations < MaxPurgePerRun {
		n, err := s.purgeOperations(ctx, cutoff, min(purgeBatch, MaxPurgePerRun-rep.Operations))
		if err != nil {
			return rep, err
		}
		rep.Operations += n
		if n == 0 {
			break
		}
	}
	for rep.Tombstones < MaxPurgePerRun {
		n, err := s.purgeTombstones(ctx, cutoff, min(purgeBatch, MaxPurgePerRun-rep.Tombstones))
		if err != nil {
			return rep, err
		}
		rep.Tombstones += n
		if n == 0 {
			break
		}
	}
	rep.More = rep.Operations == MaxPurgePerRun || rep.Tombstones == MaxPurgePerRun
	return rep, nil
}

func (s *Store) purgeOperations(ctx context.Context, cutoff string, limit int) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM applied_operations WHERE op_id IN (
    SELECT op_id FROM applied_operations WHERE applied_at < ? ORDER BY applied_at LIMIT ?)`, cutoff, limit)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// purgeTombstones は、古い印を limit まで消し、消した印の変更番号の最大を覚える(同じ取引で)。
func (s *Store) purgeTombstones(ctx context.Context, cutoff string, limit int) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int
	var top sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT count(*), max(change_seq) FROM (
    SELECT change_seq FROM book_tombstones WHERE deleted_at < ? ORDER BY change_seq LIMIT ?)`, cutoff, limit).Scan(&n, &top); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM book_tombstones WHERE id IN (
    SELECT id FROM book_tombstones WHERE deleted_at < ? ORDER BY change_seq LIMIT ?)`, cutoff, limit); err != nil {
		return 0, err
	}
	prev, err := purgedSeq(ctx, tx)
	if err != nil {
		return 0, err
	}
	if top.Int64 > prev {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			settingPurgedSeq, strconv.FormatInt(top.Int64, 10), s.stamp()); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit()
}

// purgedSeq は、消した印の変更番号の最大を返す。まだ消していなければ 0。
func purgedSeq(ctx context.Context, q querier) (int64, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingPurgedSeq).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

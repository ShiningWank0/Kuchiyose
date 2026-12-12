package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 登録コード(§19.3)。
//
// 100 ビットの乱数を、32 種類の文字で 20 文字に書く(1 文字 5 ビット)。
// 文字は Crockford の Base32 の並び(0-9 と、I・L・O・U を除く A-Z)。
// 手で打つときに見間違えやすい文字を除いてある。
// 4 文字ずつの区切りは表示のときだけ付ける([FormatCode])。
const (
	CodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	CodeLength   = 20
	// CodeTTL は、登録コードが有効な時間。
	CodeTTL = 10 * time.Minute
)

var (
	// ErrNoActiveCode は、有効な登録コードが無い(作っていない・期限切れ・使用済み)ときのエラー。
	ErrNoActiveCode = errors.New("no active pairing code")
	// ErrCodeMismatch は、送られた登録コードが有効なものと違うときのエラー。
	ErrCodeMismatch = errors.New("pairing code does not match")
	// ErrInvalidCode は、登録コードの形が決まりに合わないときのエラー。
	ErrInvalidCode = errors.New("invalid pairing code format")
)

// NewCode は、新しい登録コードを作る。
func NewCode() (string, error) {
	var b [CodeLength]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	// 256 は 32 で割り切れるので、下の 5 ビットを取れば偏りなく 32 種類になる。
	for i := range b {
		b[i] = CodeAlphabet[b[i]&31]
	}
	return string(b[:]), nil
}

// FormatCode は、表示用に 4 文字ずつ "-" で区切る。
func FormatCode(code string) string {
	var sb strings.Builder
	for i := 0; i < len(code); i += 4 {
		if i > 0 {
			sb.WriteByte('-')
		}
		sb.WriteString(code[i:min(i+4, len(code))])
	}
	return sb.String()
}

// NormalizeCode は、打ち込まれた登録コードから区切り("-" と空白)を除き、大文字にそろえて確かめる。
func NormalizeCode(input string) (string, error) {
	var sb strings.Builder
	for _, r := range input {
		switch {
		case r == '-' || r == ' ':
			continue
		case r >= 'a' && r <= 'z':
			r -= 'a' - 'A'
		}
		if r > 0x7f || strings.IndexRune(CodeAlphabet, r) < 0 {
			return "", ErrInvalidCode
		}
		sb.WriteRune(r)
	}
	if sb.Len() != CodeLength {
		return "", ErrInvalidCode
	}
	return sb.String(), nil
}

// PairingStore は、登録コードをデータベースに置く。
// 表 pairing_codes は 1 行だけ持てる(id = 1)。新しく作ると前のものは置き換わり、
// 同時に有効なのは 1 つだけになる。
type PairingStore struct {
	DB  *sql.DB
	Now func() time.Time
}

// TimeLayout は、データベースに置く時刻の書き方(UTC)。
const TimeLayout = "2006-01-02T15:04:05.000Z"

func (s *PairingStore) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Create は、新しい登録コードを作って置き、前のものを無効にする。
func (s *PairingStore) Create(ctx context.Context) (code string, expiresAt time.Time, err error) {
	code, err = NewCode()
	if err != nil {
		return "", time.Time{}, err
	}
	// データベースに置く形(ミリ秒まで)にそろえる。
	now := s.now().Truncate(time.Millisecond)
	expiresAt = now.Add(CodeTTL)
	_, err = s.DB.ExecContext(ctx,
		`INSERT OR REPLACE INTO pairing_codes (id, code, created_at, expires_at, used_at) VALUES (1, ?, ?, ?, NULL)`,
		code, now.Format(TimeLayout), expiresAt.Format(TimeLayout))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("create pairing code: %w", err)
	}
	return code, expiresAt, nil
}

// Active は、有効な登録コード(期限内で未使用)を返す。無ければ ok が false。
func (s *PairingStore) Active(ctx context.Context) (code string, ok bool, err error) {
	return activeCode(ctx, s.DB, s.now())
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func activeCode(ctx context.Context, q queryer, now time.Time) (string, bool, error) {
	var code, expires string
	var used sql.NullString
	err := q.QueryRowContext(ctx,
		`SELECT code, expires_at, used_at FROM pairing_codes WHERE id = 1`).Scan(&code, &expires, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read pairing code: %w", err)
	}
	exp, err := time.Parse(TimeLayout, expires)
	if err != nil {
		return "", false, fmt.Errorf("read pairing code: bad expires_at: %w", err)
	}
	if used.Valid || !now.Before(exp) {
		return "", false, nil
	}
	return code, true, nil
}

// Complete は、送られた登録コードが有効なものと合えば使用済みにする(1 回だけ使える)。
// 比べるときは時間が一定の比較を使う。
func (s *PairingStore) Complete(ctx context.Context, input string) error {
	given, err := NormalizeCode(input)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := s.now()
	code, ok, err := activeCode(ctx, tx, now)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNoActiveCode
	}
	if subtle.ConstantTimeCompare([]byte(given), []byte(code)) != 1 {
		return ErrCodeMismatch
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE pairing_codes SET used_at = ? WHERE id = 1 AND used_at IS NULL`, now.Format(TimeLayout))
	if err != nil {
		return fmt.Errorf("complete pairing: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNoActiveCode
	}
	return tx.Commit()
}

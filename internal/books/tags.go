package books

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Tag は、タグと、それを付けた本の数(§16.4)。
type Tag struct {
	ID    int64
	Name  string
	Books int
}

// cleanTag は、タグの名前の前後の空白を除き、決まりに合うかを確かめる。
// CSV で ";" でつなぐので(§16.5)、";" は使えない。
func cleanTag(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: tag name is empty", ErrInvalid)
	}
	if strings.Contains(name, ";") {
		return "", fmt.Errorf("%w: tag name must not contain ';'", ErrInvalid)
	}
	return name, nil
}

func cleanTags(names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		c, err := cleanTag(n)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// addTag は、タグ name を(無ければ作って)本 id に付ける。新しく付けたら true。
func addTag(ctx context.Context, q querier, id, name, now string) (bool, error) {
	if _, err := q.ExecContext(ctx,
		`INSERT INTO tags (name, created_at) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`, name, now); err != nil {
		return false, err
	}
	res, err := q.ExecContext(ctx, `INSERT INTO book_tags (book_id, tag_id)
SELECT ?, id FROM tags WHERE name = ? ON CONFLICT DO NOTHING`, id, name)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// AddTag は、本 id にタグ name を付ける。タグが無ければ作る。付けたら本の版を 1 増やす。
// 既に付いていれば何もしない。本が無ければ ErrNotFound。
func (s *Store) AddTag(ctx context.Context, id, name string) error {
	name, err := cleanTag(name)
	if err != nil {
		return err
	}
	return s.withBook(ctx, id, func(tx *sql.Tx, now string) (bool, error) {
		return addTag(ctx, tx, id, name, now)
	})
}

// RemoveTag は、本 id からタグ name を外す。外したら本の版を 1 増やす。
// 付いていなければ何もしない。タグそのものは残す。本が無ければ ErrNotFound。
func (s *Store) RemoveTag(ctx context.Context, id, name string) error {
	name = strings.TrimSpace(name)
	return s.withBook(ctx, id, func(tx *sql.Tx, now string) (bool, error) {
		res, err := tx.ExecContext(ctx,
			`DELETE FROM book_tags WHERE book_id = ? AND tag_id = (SELECT id FROM tags WHERE name = ?)`, id, name)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	})
}

// withBook は、本 id があることを確かめて fn を流し、fn が true を返したら本の版を 1 増やす。
func (s *Store) withBook(ctx context.Context, id string, fn func(tx *sql.Tx, now string) (bool, error)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM books WHERE id = ?`, id).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	now := s.stamp()
	changed, err := fn(tx, now)
	if err != nil {
		return err
	}
	if changed {
		if _, err := tx.ExecContext(ctx,
			`UPDATE books SET version = version + 1, updated_at = ? WHERE id = ?`, now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RenameTag は、タグの名前を変える。付けた本はそのまま(本の版は変えない。変更番号はトリガーが付ける)。
// 古い名前のタグが無ければ ErrNotFound、新しい名前のタグが既にあれば ErrExists。
func (s *Store) RenameTag(ctx context.Context, oldName, newName string) error {
	newName, err := cleanTag(newName)
	if err != nil {
		return err
	}
	oldName = strings.TrimSpace(oldName)
	if oldName == newName {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM tags WHERE name = ?`, newName).Scan(&exists)
	if err == nil {
		return ErrExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE tags SET name = ? WHERE name = ?`, newName, oldName)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// Tags は、全部のタグを名前の順に、付けた本の数と一緒に返す。
func (s *Store) Tags(ctx context.Context) ([]Tag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.name, count(bt.book_id)
FROM tags t LEFT JOIN book_tags bt ON bt.tag_id = t.id
GROUP BY t.id ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ts []Tag
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.Books); err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	return ts, rows.Err()
}

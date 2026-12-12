-- 0003: 毎日の引き直し(仕様書 §7)と新刊探し(§15)の記録。
--
-- 1 回の実行で引く数に上限があるので、長く引いていないものから順に引くために、最後に試した日時を持つ。
-- books の行に持つと、試すたびに変更番号(change_seq)が増え、APK が毎日全部を取り直すことになるので、別の表にする。

-- 本ごとの、最後に引き直しを試した日時と結果。本を消せば消える。
CREATE TABLE book_refresh (
    book_id      TEXT NOT NULL PRIMARY KEY REFERENCES books (id) ON DELETE CASCADE,
    attempted_at TEXT NOT NULL,
    -- 結果: どこかで見つかった / どこにも無かった / 失敗した(全部の情報源で)。
    outcome      TEXT NOT NULL CHECK (outcome IN ('found', 'not_found', 'error')),
    -- 失敗のわけ(outcome が error のとき)。
    error        TEXT NOT NULL DEFAULT ''
) STRICT, WITHOUT ROWID;

CREATE INDEX book_refresh_attempted_at ON book_refresh (attempted_at);

-- シリーズごとの、最後に新刊を探した日時と結果。series_key は books.series_norm。
CREATE TABLE series_searches (
    series_key  TEXT NOT NULL PRIMARY KEY CHECK (series_key <> ''),
    searched_at TEXT NOT NULL,
    outcome     TEXT NOT NULL CHECK (outcome IN ('found', 'not_found', 'error')),
    error       TEXT NOT NULL DEFAULT ''
) STRICT, WITHOUT ROWID;

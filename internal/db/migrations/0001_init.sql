-- 0001: 最初の表(仕様書 §6・§7・§15・§17・§19)。
--
-- 決まり:
--   - 時刻は UTC の文字列 "YYYY-MM-DDTHH:MM:SS.sssZ"(strftime('%Y-%m-%dT%H:%M:%fZ', 'now') と同じ形)。
--   - 文字の項目は、値が無いとき空文字列にする(NULL は「無い」に意味がある項目だけ)。
--   - 真偽は INTEGER の 0 / 1。
--   - 表は STRICT(型の違う値を入れられない)。

-- 本(§6.1)。
CREATE TABLE books (
    -- UUID(36 文字)。
    id               TEXT    NOT NULL PRIMARY KEY CHECK (length(id) = 36),
    -- ISBN-13(数字 13 桁)。手入力の本・電子書籍は NULL でもよい。
    -- わざと 2 冊持つ場合は copies で表すが、§17.5 の「2 冊目として登録」のために重なりは禁じない。
    isbn             TEXT    CHECK (isbn IS NULL OR (length(isbn) = 13 AND isbn NOT GLOB '*[^0-9]*')),
    title            TEXT    NOT NULL DEFAULT '',
    -- 読み。並べ替えに使う(§6.1)。
    title_reading    TEXT    NOT NULL DEFAULT '',
    subtitle         TEXT    NOT NULL DEFAULT '',
    -- 探す用に整えたタイトル(NFKC・ひらがなとカタカナをそろえたもの)。APK の写しに入れる(§17.6)。
    title_norm       TEXT    NOT NULL DEFAULT '',
    series           TEXT    NOT NULL DEFAULT '',
    -- 整えたシリーズ名。版違いの比べ(§13)・抜けた巻(§12)・APK の写し(§17.6)に使う。
    series_norm      TEXT    NOT NULL DEFAULT '',
    -- 巻の表記のまま("3"・"上"・"外伝" など)。
    volume           TEXT    NOT NULL DEFAULT '',
    -- 巻が数字のときの番号。数字でないときは NULL(§12 の抜けの計算に入れない)。
    volume_number    INTEGER CHECK (volume_number IS NULL OR volume_number >= 0),
    -- 版の名前("特装版" など)。
    edition_name     TEXT    NOT NULL DEFAULT '',
    publisher        TEXT    NOT NULL DEFAULT '',
    -- 発売日。どこまで分かっているかを書き方で表す: "YYYY"・"YYYY-MM"・"YYYY-MM-DD"(§6.1)。
    -- 文字列のまま並べ替えても日付の順になる。
    release_date     TEXT    CHECK (release_date IS NULL
                                    OR release_date GLOB '[0-9][0-9][0-9][0-9]'
                                    OR release_date GLOB '[0-9][0-9][0-9][0-9]-[01][0-9]'
                                    OR release_date GLOB '[0-9][0-9][0-9][0-9]-[01][0-9]-[0-3][0-9]'),
    -- 言語(BCP 47 の形、例 "ja"・"en")。
    language         TEXT    NOT NULL DEFAULT '',
    -- 表紙の画像ファイルの、データのフォルダーからの相対パス。無ければ NULL。
    cover_path       TEXT,
    -- 表紙をどこから取ったか: "own"(自分で撮った)、または情報源の名前。無ければ NULL。
    cover_source     TEXT,
    -- 持ち方: 持っている / 買う予定 / 手放した。手放した本も消さずに残す(§6.1・§16.2)。
    ownership        TEXT    NOT NULL DEFAULT 'owned' CHECK (ownership IN ('owned', 'wanted', 'released')),
    -- 形: 紙・電子(両方に印を付けられる。§16.1)。
    format_paper     INTEGER NOT NULL DEFAULT 1 CHECK (format_paper IN (0, 1)),
    format_ebook     INTEGER NOT NULL DEFAULT 0 CHECK (format_ebook IN (0, 1)),
    -- 読んだ / まだ読んでいない。
    is_read          INTEGER NOT NULL DEFAULT 0 CHECK (is_read IN (0, 1)),
    -- 冊数(わざと 2 冊持つ場合のため)。
    copies           INTEGER NOT NULL DEFAULT 1 CHECK (copies >= 1),
    -- 置き場所(自由な文字。§16.3)。
    location         TEXT    NOT NULL DEFAULT '',
    memo             TEXT    NOT NULL DEFAULT '',
    -- 状態: 情報待ち / 確定(§5.2・§7)。情報待ちの引き直しは登録から 90 日まで(created_at で判断する)。
    info_status      TEXT    NOT NULL DEFAULT 'pending' CHECK (info_status IN ('pending', 'confirmed')),
    -- 「別の本として扱う」の印(§13 の誤りを直すため)。1 なら版違いの比べに入れない。
    distinct_edition INTEGER NOT NULL DEFAULT 0 CHECK (distinct_edition IN (0, 1)),
    created_at       TEXT    NOT NULL,
    updated_at       TEXT    NOT NULL,
    -- 版(§17.5)。中身を変えるたびにアプリが 1 増やす。APK は操作に元の版を付けて送り、サーバーが比べる。
    -- 引き直しなど、APK の操作と食い違いにしない変更で増やすかは、アプリが決める(トリガーでは増やさない)。
    version          INTEGER NOT NULL DEFAULT 1 CHECK (version >= 1),
    -- 変更番号(§17.6)。下のトリガーが付ける。アプリは書かない。
    change_seq       INTEGER NOT NULL DEFAULT 0,
    CHECK (format_paper = 1 OR format_ebook = 1)
) STRICT;

CREATE INDEX books_isbn ON books (isbn) WHERE isbn IS NOT NULL;
CREATE INDEX books_series ON books (series_norm, volume_number) WHERE series_norm <> '';
CREATE INDEX books_ownership ON books (ownership);
CREATE INDEX books_title_reading ON books (title_reading);
CREATE INDEX books_created_at ON books (created_at);
CREATE INDEX books_release_date ON books (release_date);
CREATE INDEX books_change_seq ON books (change_seq);

-- 項目ごとの記録(§6.1 の「手で直した印」「取得の記録」、§7)。
-- field は books の列の名前、または "authors"・"cover"。
CREATE TABLE book_fields (
    book_id    TEXT    NOT NULL REFERENCES books (id) ON DELETE CASCADE,
    field      TEXT    NOT NULL,
    -- 手で直した印。1 なら毎日の引き直しで書き換えない(§7)。
    is_manual  INTEGER NOT NULL DEFAULT 0 CHECK (is_manual IN (0, 1)),
    -- 最後に値を取った情報源と日時。手で直しただけなら NULL。
    source     TEXT,
    fetched_at TEXT,
    PRIMARY KEY (book_id, field)
) STRICT, WITHOUT ROWID;

-- 著者(§6.1: 名前と役割の並び)。
CREATE TABLE book_authors (
    book_id  TEXT    NOT NULL REFERENCES books (id) ON DELETE CASCADE,
    -- 並びの順(0 から)。
    position INTEGER NOT NULL CHECK (position >= 0),
    name     TEXT    NOT NULL CHECK (name <> ''),
    -- 役割("著"・"作"・"画"・"訳" など)。分からなければ空。
    role     TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (book_id, position)
) STRICT, WITHOUT ROWID;

CREATE INDEX book_authors_name ON book_authors (name);

-- タグ(§16.4)。CSV では ";" でつなぐので(§16.5)、名前に ";" を含めない。
CREATE TABLE tags (
    id         INTEGER NOT NULL PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE CHECK (name <> '' AND instr(name, ';') = 0),
    created_at TEXT    NOT NULL
) STRICT;

CREATE TABLE book_tags (
    book_id TEXT    NOT NULL REFERENCES books (id) ON DELETE CASCADE,
    tag_id  INTEGER NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
    PRIMARY KEY (book_id, tag_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX book_tags_tag ON book_tags (tag_id);

-- 新刊の一覧(§6.2・§15)。
CREATE TABLE new_releases (
    id           INTEGER NOT NULL PRIMARY KEY,
    -- 同じ本を 2 回は入れないための鍵(§15)。ISBN があれば "isbn:<ISBN>"、
    -- 無ければ整えたシリーズ名と巻から作る。答えた本も残るので、もう一度は入らない。
    dedupe_key   TEXT    NOT NULL UNIQUE,
    isbn         TEXT    CHECK (isbn IS NULL OR (length(isbn) = 13 AND isbn NOT GLOB '*[^0-9]*')),
    title        TEXT    NOT NULL DEFAULT '',
    series       TEXT    NOT NULL DEFAULT '',
    volume       TEXT    NOT NULL DEFAULT '',
    release_date TEXT    CHECK (release_date IS NULL
                                OR release_date GLOB '[0-9][0-9][0-9][0-9]'
                                OR release_date GLOB '[0-9][0-9][0-9][0-9]-[01][0-9]'
                                OR release_date GLOB '[0-9][0-9][0-9][0-9]-[01][0-9]-[0-3][0-9]'),
    found_at     TEXT    NOT NULL,
    -- 答え: 未回答 / 入れた / 入れない。
    answer       TEXT    NOT NULL DEFAULT 'unanswered' CHECK (answer IN ('unanswered', 'added', 'declined')),
    answered_at  TEXT,
    -- 「買う予定に入れる」で作った本。
    book_id      TEXT    REFERENCES books (id) ON DELETE SET NULL,
    CHECK ((answer = 'unanswered') = (answered_at IS NULL))
) STRICT;

CREATE INDEX new_releases_answer ON new_releases (answer, found_at);

-- 情報源の結果の保存(§5.2: 同じ ISBN を何度も問い合わせない)。
CREATE TABLE source_results (
    id           INTEGER NOT NULL PRIMARY KEY,
    -- 情報源の名前。
    source       TEXT    NOT NULL,
    -- 何で引いたか: ISBN / 書名。
    query_kind   TEXT    NOT NULL CHECK (query_kind IN ('isbn', 'title')),
    query        TEXT    NOT NULL,
    -- 結果: 見つかった / 無かった / 失敗した。
    outcome      TEXT    NOT NULL CHECK (outcome IN ('found', 'not_found', 'error')),
    -- 情報源の応答の中身(見つかったとき)。
    payload      BLOB,
    content_type TEXT    NOT NULL DEFAULT '',
    fetched_at   TEXT    NOT NULL,
    UNIQUE (source, query_kind, query)
) STRICT;

-- 設定(§4: 情報源の API の鍵・引き直しの時刻など)。
CREATE TABLE settings (
    key        TEXT NOT NULL PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
) STRICT, WITHOUT ROWID;

-- 登録コード(§19.3)。同時に有効なのは 1 つだけなので、1 行(id = 1)しか持てない。
-- 作り直すと置き換わる。サーバーは登録の証明(HMAC)を作るのにコードそのものが要るので、コードのまま持つ。
CREATE TABLE pairing_codes (
    id         INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    code       TEXT    NOT NULL CHECK (length(code) = 20),
    created_at TEXT    NOT NULL,
    expires_at TEXT    NOT NULL,
    -- 使った日時(1 回だけ使える)。
    used_at    TEXT
) STRICT;

-- APK の操作の ID(§17.1: 同じ操作を 2 回送っても 1 回だけ反映する)。
CREATE TABLE applied_operations (
    -- 端末で作った UUID。
    op_id      TEXT NOT NULL PRIMARY KEY CHECK (length(op_id) = 36),
    -- 操作の種類(追加・表紙・持ち方の変更・読んだの変更・削除など)。
    kind       TEXT NOT NULL,
    -- 操作の対象の本。本が後で消えても記録は残すので、外部キーにしない。
    book_id    TEXT,
    -- 1 回目に返した結果(JSON)。同じ ID がまた来たら、反映せずにこれを返す(§17.4)。
    result     TEXT NOT NULL,
    applied_at TEXT NOT NULL
) STRICT, WITHOUT ROWID;

-- 変更番号(§17.6)。本が変わるたびに 1 増える。APK は前回の番号より後の変更だけを取る。
CREATE TABLE change_counter (
    id    INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    value INTEGER NOT NULL
) STRICT;

INSERT INTO change_counter (id, value) VALUES (1, 0);

-- 消した本の記録。APK の写しから消すため(§17.6)と、§17.5 の「Web で削除されていた」を見分けるため。
CREATE TABLE book_tombstones (
    id         TEXT    NOT NULL PRIMARY KEY,
    deleted_at TEXT    NOT NULL,
    change_seq INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

CREATE INDEX book_tombstones_change_seq ON book_tombstones (change_seq);

-- 変更番号を付けるトリガー。
-- 本の行の追加・変更・削除と、写しに入る項目(タグ)の変更で、番号を 1 増やして本に付ける。
-- 1 つの文で変わった本は同じ番号になる。書き込みは 1 つずつ順に確定するので、番号は確定の順に増える。
-- books を更新するトリガーの中の UPDATE は change_seq を変えるので、WHEN の条件で二重には増えない。

CREATE TRIGGER books_change_after_insert AFTER INSERT ON books
BEGIN
    UPDATE change_counter SET value = value + 1 WHERE id = 1;
    DELETE FROM book_tombstones WHERE id = NEW.id;
    UPDATE books SET change_seq = (SELECT value FROM change_counter WHERE id = 1) WHERE id = NEW.id;
END;

CREATE TRIGGER books_change_after_update AFTER UPDATE ON books
WHEN NEW.change_seq = OLD.change_seq
BEGIN
    UPDATE change_counter SET value = value + 1 WHERE id = 1;
    UPDATE books SET change_seq = (SELECT value FROM change_counter WHERE id = 1) WHERE id = NEW.id;
END;

CREATE TRIGGER books_change_after_delete AFTER DELETE ON books
BEGIN
    UPDATE change_counter SET value = value + 1 WHERE id = 1;
    INSERT OR REPLACE INTO book_tombstones (id, deleted_at, change_seq)
    VALUES (OLD.id, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), (SELECT value FROM change_counter WHERE id = 1));
END;

CREATE TRIGGER book_tags_change_after_insert AFTER INSERT ON book_tags
BEGIN
    UPDATE change_counter SET value = value + 1 WHERE id = 1;
    UPDATE books SET change_seq = (SELECT value FROM change_counter WHERE id = 1) WHERE id = NEW.book_id;
END;

-- 本を消したときの連鎖の削除では、本はもう無いので番号を増やさない。
CREATE TRIGGER book_tags_change_after_delete AFTER DELETE ON book_tags
WHEN EXISTS (SELECT 1 FROM books WHERE id = OLD.book_id)
BEGIN
    UPDATE change_counter SET value = value + 1 WHERE id = 1;
    UPDATE books SET change_seq = (SELECT value FROM change_counter WHERE id = 1) WHERE id = OLD.book_id;
END;

CREATE TRIGGER tags_change_after_rename AFTER UPDATE OF name ON tags
WHEN NEW.name IS NOT OLD.name
BEGIN
    UPDATE change_counter SET value = value + 1 WHERE id = 1;
    UPDATE books SET change_seq = (SELECT value FROM change_counter WHERE id = 1)
    WHERE id IN (SELECT book_id FROM book_tags WHERE tag_id = NEW.id);
END;

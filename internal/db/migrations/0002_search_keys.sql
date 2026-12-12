-- 0002: 探す・並べる・比べるための、整えた形の列(仕様書 §11・§13)。
--
-- 値はアプリ(internal/normalize)が書く。NFKC とカタカナ→ひらがなを SQL ではできないため、列に持つ。

-- タイトルの読みを整えたもの(normalize.Search)。読みが無ければ空。
--   - 並べ替え(§11 の「タイトル(読み)」): 情報源の読みはカタカナ、手で打った読みはひらがなのことが
--     多いので、そろえてから並べる。読みが空の本はタイトルの写し(title_norm)で並べる。
--   - 版違いの比べ(§13 の「タイトルの読みが同じ」)。
ALTER TABLE books ADD COLUMN title_reading_norm TEXT NOT NULL DEFAULT '';

CREATE INDEX books_title_reading_norm ON books (title_reading_norm) WHERE title_reading_norm <> '';

-- 著者の名前を整えたもの(normalize.Search)。著者で探すとき(§11)に、全角・半角やかなの違いを無視するため。
ALTER TABLE book_authors ADD COLUMN name_norm TEXT NOT NULL DEFAULT '';

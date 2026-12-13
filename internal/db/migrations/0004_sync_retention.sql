-- 送られた操作の記録と消した本の印を 180 日で消す(§17.6)ための索引。
-- 毎日の引き直しで、古いものから上限の数ずつ消す。
CREATE INDEX applied_operations_applied_at ON applied_operations (applied_at);
CREATE INDEX book_tombstones_deleted_at ON book_tombstones (deleted_at);

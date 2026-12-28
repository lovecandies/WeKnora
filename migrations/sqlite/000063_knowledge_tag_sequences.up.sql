-- SQLite allocates knowledge_tags.seq_id in application code because the table's
-- primary key is a TEXT UUID and SQLite only supports AUTOINCREMENT on an
-- INTEGER PRIMARY KEY. Keep a monotonic high-water mark so hard-deleting tags
-- cannot reuse seq_id values that stale API callers may still hold.
CREATE TABLE IF NOT EXISTS knowledge_tag_sequences (
    name VARCHAR(64) PRIMARY KEY,
    value BIGINT NOT NULL
);

INSERT OR IGNORE INTO knowledge_tag_sequences (name, value)
VALUES ('knowledge_tags', COALESCE((SELECT MAX(seq_id) FROM knowledge_tags), 0));

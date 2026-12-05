-- A table with 10 million rows for paging and export tests.
USE shop;
CREATE TABLE events (
    id         BIGINT PRIMARY KEY,
    kind       VARCHAR(10) NOT NULL,
    payload    VARCHAR(32),
    created_at DATETIME NOT NULL
);
INSERT INTO events
SELECT seq, ELT(1 + seq % 3, 'view', 'click', 'buy'), MD5(seq), NOW() - INTERVAL seq SECOND
FROM seq_1_to_10000000;
ANALYZE TABLE events;

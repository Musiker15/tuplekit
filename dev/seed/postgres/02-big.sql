-- A table with 10 million rows for paging and export tests.
CREATE TABLE shop.events (
    id         bigint PRIMARY KEY,
    kind       text NOT NULL,
    payload    text,
    created_at timestamptz NOT NULL
);
INSERT INTO shop.events
SELECT g, (ARRAY['view','click','buy'])[1 + g % 3], md5(g::text), now() - g * interval '1 second'
FROM generate_series(1, 10000000) AS g;
ANALYZE shop.events;

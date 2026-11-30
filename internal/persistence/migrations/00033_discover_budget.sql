-- +goose NO TRANSACTION
-- +goose Up
ALTER TABLE event_snapshots ADD COLUMN min_usd DECIMAL(30,12) NULL;

-- Match the write projection: only usable, nonnegative decimal USD minima.
UPDATE event_snapshots s SET min_usd=(
    SELECT MIN(CAST(p.amount AS DECIMAL(30,12)))
    FROM JSON_TABLE(s.snapshot, '$.price_ranges[*]' COLUMNS(
        currency TEXT PATH '$.currency', amount TEXT PATH '$.min'
    )) p
    WHERE BINARY p.currency='USD' AND p.amount REGEXP '^[0-9]{1,18}([.][0-9]{1,12})?$'
);

-- +goose Down
ALTER TABLE event_snapshots DROP COLUMN min_usd;

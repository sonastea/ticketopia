-- +goose NO TRANSACTION
-- +goose Up
-- Keep the provider's offset. Project on write (including existing rows),
-- so venue summaries need neither snapshot decoding nor a history scan.
ALTER TABLE event_snapshots ADD COLUMN public_sale_start VARCHAR(40)
    GENERATED ALWAYS AS (CASE WHEN COALESCE(JSON_VALUE(snapshot,'$.public_sale.start_tbd'),'0') = '0'
        THEN JSON_VALUE(snapshot,'$.public_sale.start') END) PERSISTENT;

-- +goose Down
ALTER TABLE event_snapshots DROP COLUMN public_sale_start;

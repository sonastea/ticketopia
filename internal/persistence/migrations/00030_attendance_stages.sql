-- +goose NO TRANSACTION
-- +goose Up
-- Going and Went are later stages of the same choice as Interested, with
-- the same visibility: one row per person and event. Existing choices stay
-- Interested. stage_at is when the current stage was chosen (NULL for
-- choices that never changed stage).
ALTER TABLE event_interests
    ADD COLUMN stage ENUM('interested', 'going', 'went') NOT NULL DEFAULT 'interested',
    ADD COLUMN stage_at DATETIME(6) NULL;

-- +goose Down
ALTER TABLE event_interests DROP COLUMN stage_at, DROP COLUMN stage;

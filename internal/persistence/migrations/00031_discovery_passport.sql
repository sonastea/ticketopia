-- +goose NO TRANSACTION
-- +goose Up
-- A person's optional next discovery for their private passport: one venue
-- or genre to aim for. The passport itself is read from saves, Interested
-- choices, recommendations and follows; this is the only state it adds.
-- name and category_id are the stored listing's at the time of choosing, so
-- the choice still reads well when no listing remains. It never expires and
-- cascades with its account.
CREATE TABLE passport_goals (
    account_id VARBINARY(32) NOT NULL PRIMARY KEY,
    kind ENUM('venue', 'genre') NOT NULL,
    target_id VARBINARY(300) NOT NULL,
    category_id VARBINARY(300) NULL,
    name VARCHAR(300) NOT NULL,
    location VARCHAR(300) NOT NULL DEFAULT '',
    chosen_at DATETIME(6) NOT NULL,
    CONSTRAINT passport_goal_account_fk FOREIGN KEY (account_id) REFERENCES accounts(account_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE passport_goals;

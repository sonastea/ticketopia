-- +goose NO TRANSACTION
-- +goose Up
-- Pick swaps: one show sent to one friend with a sentence about why. A pick
-- starts as a private link (only its SHA-256 hash is stored); the first other
-- signed-in account to react becomes its recipient, and only the two of them
-- see it afterwards. A pick sent back replies in the same thread to the
-- original sender, so it has a recipient and no link. account_id is the
-- sender. Reasons are plain text of at most 280 characters.
CREATE TABLE picks (
    pick_id VARBINARY(32) NOT NULL PRIMARY KEY,
    account_id VARBINARY(32) NOT NULL,
    event_id VARBINARY(300) NOT NULL,
    reason VARCHAR(280) NOT NULL,
    link_hash BINARY(32) NULL,
    thread_id VARBINARY(32) NOT NULL,
    reply_to VARBINARY(32) NULL,
    recipient_id VARBINARY(32) NULL,
    reaction ENUM('saved', 'not_for_me', 'went') NULL,
    reacted_at DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    revoked_at DATETIME(6) NULL,
    hidden_at DATETIME(6) NULL,
    review_version BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY pick_link (link_hash),
    UNIQUE KEY pick_back (reply_to),
    INDEX pick_sender (account_id, created_at, pick_id),
    INDEX pick_recipient (recipient_id, created_at, pick_id),
    INDEX pick_thread (thread_id, created_at, pick_id),
    CONSTRAINT pick_sender_fk FOREIGN KEY (account_id) REFERENCES accounts(account_id) ON DELETE CASCADE,
    CONSTRAINT pick_recipient_fk FOREIGN KEY (recipient_id) REFERENCES accounts(account_id) ON DELETE SET NULL,
    CONSTRAINT pick_event_fk FOREIGN KEY (event_id) REFERENCES event_snapshots(event_id),
    CONSTRAINT pick_reply_fk FOREIGN KEY (reply_to) REFERENCES picks(pick_id) ON DELETE CASCADE,
    CHECK ((link_hash IS NULL) <> (reply_to IS NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- In-app updates about picks: kind 'reaction' tells a pick's sender its
-- recipient reacted; kind 'pick' tells a pick back's recipient it arrived.
-- One envelope per account, pick and kind; a changed reaction makes it
-- unread again. Content is read from the pick when the inbox loads.
CREATE TABLE pick_notifications (
    notification_id VARBINARY(32) NOT NULL PRIMARY KEY,
    account_id VARBINARY(32) NOT NULL,
    pick_id VARBINARY(32) NOT NULL,
    kind ENUM('reaction', 'pick') NOT NULL,
    available_at DATETIME(6) NOT NULL,
    read_at DATETIME(6) NULL,
    UNIQUE KEY pick_notification_once (account_id, pick_id, kind),
    INDEX pick_notification_inbox (account_id, available_at, notification_id),
    INDEX pick_notification_pick (pick_id),
    CONSTRAINT pick_notification_account_fk FOREIGN KEY (account_id) REFERENCES accounts(account_id) ON DELETE CASCADE,
    CONSTRAINT pick_notification_pick_fk FOREIGN KEY (pick_id) REFERENCES picks(pick_id) ON DELETE CASCADE
) ENGINE=InnoDB;

-- Moderation reviews a pick's reason through the same reports, decisions and
-- appeals as discussion posts: each report or decision names exactly one
-- subject. Existing rows keep their post.
ALTER TABLE moderation_reports MODIFY post_id VARBINARY(32) NULL,
    ADD COLUMN pick_id VARBINARY(32) NULL AFTER post_id,
    ADD UNIQUE KEY report_pick_retry (reporter_id, pick_id),
    ADD INDEX report_pick_queue (pick_id, decision_id),
    ADD INDEX report_pick_history (pick_id, created_at, report_id),
    ADD CONSTRAINT report_pick_fk FOREIGN KEY (pick_id) REFERENCES picks(pick_id),
    ADD CONSTRAINT report_subject CHECK ((post_id IS NULL) <> (pick_id IS NULL));
ALTER TABLE moderation_decisions MODIFY post_id VARBINARY(32) NULL,
    ADD COLUMN pick_id VARBINARY(32) NULL AFTER post_id,
    ADD INDEX decision_pick (pick_id, created_at, decision_id),
    ADD CONSTRAINT decision_pick_fk FOREIGN KEY (pick_id) REFERENCES picks(pick_id),
    ADD CONSTRAINT decision_subject CHECK ((post_id IS NULL) <> (pick_id IS NULL));

-- +goose Down
ALTER TABLE moderation_decisions DROP CONSTRAINT decision_subject, DROP FOREIGN KEY decision_pick_fk, DROP INDEX decision_pick, DROP COLUMN pick_id, MODIFY post_id VARBINARY(32) NOT NULL;
ALTER TABLE moderation_reports DROP CONSTRAINT report_subject, DROP FOREIGN KEY report_pick_fk, DROP INDEX report_pick_history, DROP INDEX report_pick_queue, DROP INDEX report_pick_retry, DROP COLUMN pick_id, MODIFY post_id VARBINARY(32) NOT NULL;
DROP TABLE pick_notifications;
DROP TABLE picks;

-- Per-user exploration workspace file storage quota override (#299).
-- NULL means the global default (50 MB per user).
ALTER TABLE users
    ADD COLUMN exploration_file_quota_bytes BIGINT
    CHECK (exploration_file_quota_bytes IS NULL OR exploration_file_quota_bytes >= 0);

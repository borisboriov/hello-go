-- +goose Up
CREATE TABLE ledger_cache_versions (
    user_id BIGINT PRIMARY KEY,
    report_version BIGINT NOT NULL DEFAULT 0,
    budgets_version BIGINT NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE ledger_cache_versions;

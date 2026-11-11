-- +goose Up
CREATE INDEX IF NOT EXISTS completed_analyses_saved_idx ON completed_analyses (saved_at DESC, id DESC);

-- +goose Down
DROP INDEX IF EXISTS completed_analyses_saved_idx;

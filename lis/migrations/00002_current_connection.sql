-- +goose Up
ALTER TABLE integration_connections ADD COLUMN is_current boolean NOT NULL DEFAULT false;
UPDATE integration_connections SET is_current=true WHERE id=(SELECT id FROM integration_connections ORDER BY updated_at DESC,id LIMIT 1);
CREATE UNIQUE INDEX integration_connections_current_idx ON integration_connections(is_current) WHERE is_current;

-- +goose Down
DROP INDEX integration_connections_current_idx;
ALTER TABLE integration_connections DROP COLUMN is_current;

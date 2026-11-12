-- +goose Up
ALTER TABLE integration_connections
    ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS connected_once boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS is_disconnected boolean NOT NULL DEFAULT false;
UPDATE integration_connections c SET display_name = CASE WHEN display_name='' THEN his_origin ELSE display_name END,
    connected_once = connected_once OR ((NOT requires_reconnection AND access_token_ciphertext IS NOT NULL)
        OR EXISTS (SELECT 1 FROM completed_analyses h WHERE h.his_endpoint_id=c.his_endpoint_id));

-- +goose Down
ALTER TABLE integration_connections
    DROP COLUMN is_disconnected,
    DROP COLUMN connected_once,
    DROP COLUMN display_name;

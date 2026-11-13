package db

const historyRowsSQL = `WITH completed_analyses_history AS (
SELECT DISTINCT ON (
    regexp_replace(c.his_origin, ':443$', ''), h.service_request_id, h.observation_id,
    h.patient_id, h.practitioner_id, h.loinc_code, h.result_value, h.authored_at, h.issued_at
) h.*, c.display_name, c.his_origin,
    regexp_replace(c.his_origin, ':443$', '') AS history_origin
FROM completed_analyses h
JOIN integration_connections c ON c.his_endpoint_id = h.his_endpoint_id
ORDER BY regexp_replace(c.his_origin, ':443$', ''), h.service_request_id, h.observation_id,
    h.patient_id, h.practitioner_id, h.loinc_code, h.result_value, h.authored_at, h.issued_at,
    h.saved_at, h.id
) `

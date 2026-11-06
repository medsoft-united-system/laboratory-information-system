CREATE TABLE integration_connections (
 id uuid PRIMARY KEY,
 his_endpoint_id uuid NOT NULL UNIQUE,
 his_origin text NOT NULL,
 configuration_version bigint NOT NULL DEFAULT 1 CHECK (configuration_version > 0),
 api_key_ciphertext bytea,
 access_token_ciphertext bytea,
 refresh_token_ciphertext bytea,
 access_expires_at timestamptz,
 refresh_expires_at timestamptz,
 requires_reconnection boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE completed_analyses (
 id uuid PRIMARY KEY,
 his_endpoint_id uuid NOT NULL REFERENCES integration_connections(his_endpoint_id),
 service_request_id uuid NOT NULL,
 observation_id uuid NOT NULL,
 patient_id uuid NOT NULL,
 practitioner_id uuid NOT NULL,
 loinc_code text NOT NULL,
 test_name text NOT NULL,
 patient_name text NOT NULL,
 result_value text NOT NULL CHECK (char_length(result_value) BETWEEN 1 AND 2000),
 authored_at timestamptz NOT NULL,
 issued_at timestamptz NOT NULL,
 saved_at timestamptz NOT NULL DEFAULT now(),
 service_request_snapshot jsonb NOT NULL CHECK (jsonb_typeof(service_request_snapshot) = 'object'),
 patient_snapshot jsonb NOT NULL CHECK (jsonb_typeof(patient_snapshot) = 'object'),
 practitioner_snapshot jsonb NOT NULL CHECK (jsonb_typeof(practitioner_snapshot) = 'object'),
 observation_snapshot jsonb NOT NULL CHECK (jsonb_typeof(observation_snapshot) = 'object'),
 UNIQUE (his_endpoint_id, service_request_id),
 UNIQUE (his_endpoint_id, observation_id)
);
CREATE INDEX completed_analyses_history_idx ON completed_analyses (issued_at DESC, id);
CREATE INDEX completed_analyses_patient_idx ON completed_analyses (patient_id);

CREATE TABLE IF NOT EXISTS oauth_clients (
 client_id text PRIMARY KEY,
 client_name text NOT NULL,
 client_type text NOT NULL CHECK (client_type IN ('public','confidential')),
 description text,
 redirect_uris jsonb NOT NULL,
 grant_types jsonb NOT NULL,
 allowed_scopes jsonb NOT NULL,
 client_secret_hash bytea,
 active boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((client_type='public' AND client_secret_hash IS NULL) OR (client_type='confidential' AND client_secret_hash IS NOT NULL AND octet_length(client_secret_hash)=32))
);
ALTER TABLE oauth_clients
 ADD COLUMN IF NOT EXISTS response_types jsonb GENERATED ALWAYS AS ('["code"]'::jsonb) STORED,
 ADD COLUMN IF NOT EXISTS token_endpoint_auth_method text GENERATED ALWAYS AS (CASE WHEN client_type = 'confidential' THEN 'client_secret_post' ELSE 'none' END) STORED;

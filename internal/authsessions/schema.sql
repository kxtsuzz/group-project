CREATE TABLE IF NOT EXISTS auth_refresh_sessions (
 token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash)=32),
 client_id text NOT NULL,
 user_id text NOT NULL,
 resource text NOT NULL,
 scope jsonb NOT NULL CHECK (jsonb_typeof(scope)='array'),
 created_at timestamptz NOT NULL,
 expires_at timestamptz NOT NULL CHECK (expires_at>created_at)
);

CREATE INDEX IF NOT EXISTS auth_refresh_sessions_user_id_idx ON auth_refresh_sessions(user_id);

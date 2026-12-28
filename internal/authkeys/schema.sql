DO $$
BEGIN
    IF to_regtype('taskcloud_signing_algorithm') IS NULL THEN
        CREATE TYPE taskcloud_signing_algorithm AS ENUM ('RS256');
    END IF;
END
$$;
CREATE TABLE IF NOT EXISTS taskcloud_signing_keys (
    kid text PRIMARY KEY,
    algorithm taskcloud_signing_algorithm NOT NULL,
    private_key text NOT NULL,
    public_key text NOT NULL,
    is_active boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deactivated_at timestamptz,
    CHECK (NOT is_active OR deactivated_at IS NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS taskcloud_signing_keys_active_idx
    ON taskcloud_signing_keys (is_active) WHERE is_active;

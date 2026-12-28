CREATE TABLE IF NOT EXISTS auth_users (
 user_id text PRIMARY KEY CHECK (user_id ~ '^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$'),
 idp text NOT NULL CHECK (idp IN ('github','yandex')),
 idp_user_id text NOT NULL CHECK (btrim(idp_user_id) <> ''),
 display_name text NOT NULL,
 system_role text NOT NULL DEFAULT 'user' CHECK (system_role IN ('user','admin')),
 active boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE (idp,idp_user_id)
);

CREATE OR REPLACE FUNCTION auth_users_touch_updated_at()
RETURNS trigger LANGUAGE plpgsql AS $body$
BEGIN
 NEW.created_at := OLD.created_at;
 NEW.updated_at := clock_timestamp();
 RETURN NEW;
END;
$body$;

CREATE OR REPLACE TRIGGER auth_users_touch_updated_at
BEFORE UPDATE OF system_role, active, display_name ON auth_users
FOR EACH ROW WHEN (
 OLD.system_role IS DISTINCT FROM NEW.system_role OR
 OLD.active IS DISTINCT FROM NEW.active OR
 OLD.display_name IS DISTINCT FROM NEW.display_name
)
EXECUTE FUNCTION auth_users_touch_updated_at();

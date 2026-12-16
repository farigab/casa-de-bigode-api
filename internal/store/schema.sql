CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL DEFAULT '',
    password_hash TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Existing accounts can import a local save once during the migration rollout.
-- New registrations explicitly disable this legacy path.
ALTER TABLE users ADD COLUMN IF NOT EXISTS legacy_import_allowed BOOLEAN NOT NULL DEFAULT TRUE;

CREATE TABLE IF NOT EXISTS oauth_identities (
    provider TEXT NOT NULL,
    subject TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, subject),
    UNIQUE (user_id, provider)
);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash BYTEA PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS sessions_expiry_idx ON sessions (expires_at);
CREATE INDEX IF NOT EXISTS sessions_user_idx ON sessions (user_id);

CREATE TABLE IF NOT EXISTS game_saves (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    state JSONB NOT NULL,
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS guest_saves (
    token_hash BYTEA PRIMARY KEY,
    state JSONB NOT NULL,
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    expires_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS guest_saves_expiry_idx ON guest_saves (expires_at);

CREATE TABLE IF NOT EXISTS dots_rooms (
    code TEXT PRIMARY KEY,
    host_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    guest_id UUID REFERENCES users(id) ON DELETE SET NULL,
    host_name TEXT NOT NULL,
    guest_name TEXT NOT NULL DEFAULT '',
    horizontal JSONB NOT NULL DEFAULT '[false,false,false,false,false,false,false,false,false,false,false,false]'::jsonb,
    vertical JSONB NOT NULL DEFAULT '[false,false,false,false,false,false,false,false,false,false,false,false]'::jsonb,
    horizontal_owner JSONB NOT NULL DEFAULT '[-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1]'::jsonb,
    vertical_owner JSONB NOT NULL DEFAULT '[-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1]'::jsonb,
    boxes JSONB NOT NULL DEFAULT '[-1,-1,-1,-1,-1,-1,-1,-1,-1]'::jsonb,
    turn SMALLINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'waiting',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE dots_rooms ADD COLUMN IF NOT EXISTS horizontal_owner JSONB NOT NULL DEFAULT '[-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1]'::jsonb;
ALTER TABLE dots_rooms ADD COLUMN IF NOT EXISTS vertical_owner JSONB NOT NULL DEFAULT '[-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1,-1]'::jsonb;
CREATE INDEX IF NOT EXISTS dots_rooms_updated_idx ON dots_rooms (updated_at);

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

CREATE TABLE IF NOT EXISTS password_resets (
    token_hash BYTEA PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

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

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS active_at timestamptz;
CREATE INDEX IF NOT EXISTS sessions_active_idx ON sessions(active_at) WHERE active_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS coin_campaigns (
    code text PRIMARY KEY CHECK (length(btrim(code)) BETWEEN 1 AND 100),
    amount integer NOT NULL CHECK (amount > 0),
    sent_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS coin_gifts (
    user_id uuid REFERENCES users ON DELETE CASCADE,
    campaign text REFERENCES coin_campaigns,
    seen_at timestamptz,
    PRIMARY KEY (user_id, campaign)
);

-- A shared account id lets players invite visitors without exposing email addresses.
CREATE TABLE IF NOT EXISTS social_snacks (
    id BIGSERIAL PRIMARY KEY,
    owner_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    visitor_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    visitor_name TEXT NOT NULL DEFAULT '',
    cat_id TEXT NOT NULL CHECK (cat_id IN ('canela','nina','bento','eclipse','nuvem','pingo','moka','salem')),
    visit_day DATE NOT NULL DEFAULT CURRENT_DATE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (owner_id <> visitor_id),
    UNIQUE (owner_id, visitor_id, visit_day)
);
CREATE INDEX IF NOT EXISTS social_snacks_owner_created_idx ON social_snacks(owner_id, created_at DESC);

CREATE OR REPLACE FUNCTION gift_online(campaign_code text, coins integer DEFAULT 2000)
RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE
    campaign_row coin_campaigns%ROWTYPE;
    credited_count bigint;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended(btrim(campaign_code), 0));
    INSERT INTO coin_campaigns(code, amount) VALUES (btrim(campaign_code), coins)
    ON CONFLICT DO NOTHING;
    SELECT * INTO campaign_row FROM coin_campaigns WHERE code = btrim(campaign_code);

    WITH credited AS (
        UPDATE game_saves g SET
            state = jsonb_set(g.state, '{coins}', to_jsonb((g.state->>'coins')::numeric + campaign_row.amount)),
            revision = g.revision + 1, updated_at = now()
        FROM users u
        WHERE g.state->>'version' = '11' AND jsonb_typeof(g.state->'coins') = 'number'
          AND u.id = g.user_id
          AND u.created_at < date_trunc('day', campaign_row.sent_at)
          AND NOT EXISTS (SELECT FROM coin_gifts existing
              WHERE existing.user_id = g.user_id AND existing.campaign = campaign_row.code)
        RETURNING g.user_id
    ), receipts AS (
        INSERT INTO coin_gifts(user_id, campaign) SELECT user_id, campaign_row.code FROM credited RETURNING user_id
    )
    SELECT count(*) INTO credited_count FROM receipts;
    RETURN credited_count;
END;
$$;
REVOKE EXECUTE ON FUNCTION gift_online(text, integer) FROM PUBLIC;

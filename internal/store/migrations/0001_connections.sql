-- The ownCloud account of a person. The tokens are encrypted by the app.
CREATE TABLE connections (
    actor_id      uuid PRIMARY KEY,
    account_name  text NOT NULL,
    access_token  bytea NOT NULL,
    refresh_token bytea NOT NULL,
    expires_at    timestamptz NOT NULL,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);

-- A browser that may use the picker as a person. Only a hash of the
-- session's token is kept.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    actor_id   uuid NOT NULL REFERENCES connections (actor_id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE INDEX sessions_actor ON sessions (actor_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

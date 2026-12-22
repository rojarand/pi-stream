-- +goose Up
CREATE TABLE accounts (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text        NOT NULL UNIQUE,   -- stored lower-case
    password_hash text,                          -- NULL allows future external identity providers
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE machines (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id      uuid        NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    name            text        NOT NULL,
    credential_hash bytea       UNIQUE,          -- SHA-256 of the machine credential; NULL means revoked
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_seen_at    timestamptz
);
CREATE INDEX machines_account_id ON machines (account_id);

CREATE TABLE cameras (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    machine_id   uuid        NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    name         text        NOT NULL,
    device_id    text        NOT NULL,
    status       text        NOT NULL CHECK (status IN ('available', 'unavailable')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz,
    UNIQUE (machine_id, device_id)
);
CREATE INDEX cameras_machine_id ON cameras (machine_id);

CREATE TABLE sessions (
    id                          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id                  uuid        NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    refresh_token_hash          bytea       NOT NULL UNIQUE,  -- SHA-256 of the current refresh token
    previous_refresh_token_hash bytea       UNIQUE,           -- the token it replaced, for reuse detection
    expires_at                  timestamptz NOT NULL,
    created_at                  timestamptz NOT NULL DEFAULT now(),
    last_used_at                timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_account_id ON sessions (account_id);

-- +goose Down
DROP TABLE sessions;
DROP TABLE cameras;
DROP TABLE machines;
DROP TABLE accounts;

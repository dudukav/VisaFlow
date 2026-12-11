CREATE TABLE users (
    id uuid PRIMARY KEY,
    telegram_user_id bigint NOT NULL UNIQUE CHECK (telegram_user_id > 0),
    telegram_display_name text NOT NULL,
    role text NOT NULL CHECK (role IN ('applicant', 'administrator')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE sessions (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) > 0),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at),
    revoked_at timestamptz
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

CREATE TABLE consents (
    version text PRIMARY KEY,
    title text NOT NULL,
    body text NOT NULL,
    effective_at timestamptz NOT NULL
);

CREATE TABLE consent_acceptances (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    consent_version text NOT NULL REFERENCES consents (version),
    accepted_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, consent_version)
);

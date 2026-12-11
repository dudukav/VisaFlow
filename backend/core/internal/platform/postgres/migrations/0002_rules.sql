CREATE TABLE rule_sources (
    id uuid PRIMARY KEY,
    name text NOT NULL,
    official_url text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    verified_at timestamptz
);

CREATE TABLE rulesets (
    id uuid PRIMARY KEY,
    country_code text NOT NULL CHECK (country_code ~ '^[A-Z]{2}$'),
    version text NOT NULL,
    status text NOT NULL CHECK (status IN ('draft', 'review', 'published', 'superseded')),
    created_at timestamptz NOT NULL,
    published_at timestamptz,
    UNIQUE (country_code, version),
    CHECK (status NOT IN ('published', 'superseded') OR published_at IS NOT NULL)
);

CREATE INDEX rulesets_published_country_idx ON rulesets (country_code, published_at DESC)
    WHERE status = 'published';

CREATE TABLE rules (
    id uuid PRIMARY KEY,
    ruleset_id uuid NOT NULL REFERENCES rulesets (id) ON DELETE CASCADE,
    source_id uuid NOT NULL REFERENCES rule_sources (id),
    source_verified_at timestamptz NOT NULL,
    condition jsonb NOT NULL CHECK (jsonb_typeof(condition) = 'object'),
    action jsonb NOT NULL CHECK (jsonb_typeof(action) = 'object'),
    UNIQUE (ruleset_id, id, source_id)
);

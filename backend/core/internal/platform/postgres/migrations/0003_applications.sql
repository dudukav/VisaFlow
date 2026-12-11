CREATE TABLE applications (
    id uuid PRIMARY KEY,
    owner_id uuid NOT NULL REFERENCES users (id),
    country_code text NOT NULL CHECK (country_code ~ '^[A-Z]{2}$'),
    visa_type text NOT NULL,
    purpose text NOT NULL,
    trip_starts_on date NOT NULL,
    trip_ends_on date NOT NULL CHECK (trip_ends_on >= trip_starts_on),
    submission_city_code text NOT NULL,
    applicant_date_of_birth date NOT NULL,
    employment_status text NOT NULL CHECK (employment_status IN (
        'employed', 'self_employed', 'student', 'retired', 'unemployed'
    )),
    access_mode text NOT NULL CHECK (access_mode IN ('organizer_only', 'shared')),
    organizer_consent_attested boolean NOT NULL DEFAULT false,
    status text NOT NULL CHECK (status IN (
        'draft', 'awaiting_activation', 'active', 'upgrade_required', 'closed'
    )),
    ruleset_id uuid REFERENCES rulesets (id),
    visit_date date,
    requirements_update_required boolean NOT NULL DEFAULT false,
    retention_scheduled_for timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX applications_owner_created_idx ON applications (owner_id, created_at DESC, id);

CREATE TABLE application_members (
    id uuid PRIMARY KEY,
    application_id uuid NOT NULL REFERENCES applications (id) ON DELETE CASCADE,
    display_name text NOT NULL,
    date_of_birth date NOT NULL,
    relationship text NOT NULL CHECK (relationship IN (
        'spouse', 'child', 'parent', 'sibling', 'relative', 'friend', 'other'
    )),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (application_id, id)
);

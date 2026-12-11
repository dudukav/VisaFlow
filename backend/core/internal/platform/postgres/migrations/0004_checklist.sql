CREATE TABLE checklists (
    application_id uuid PRIMARY KEY REFERENCES applications (id) ON DELETE CASCADE,
    ruleset_id uuid NOT NULL REFERENCES rulesets (id),
    generated_at timestamptz NOT NULL,
    UNIQUE (application_id, ruleset_id)
);

CREATE TABLE checklist_items (
    id uuid PRIMARY KEY,
    application_id uuid NOT NULL,
    ruleset_id uuid NOT NULL,
    title text NOT NULL,
    description text NOT NULL DEFAULT '',
    scope text NOT NULL CHECK (scope IN ('application', 'applicant', 'family_member')),
    member_id uuid,
    kind text NOT NULL CHECK (kind IN ('action', 'document')),
    document_type text CHECK (document_type IN ('visa_application_form', 'employment_certificate', 'bank_statement')),
    status text NOT NULL CHECK (status IN ('todo', 'in_progress', 'done', 'not_applicable')),
    rule_id uuid NOT NULL,
    source_id uuid NOT NULL,
    UNIQUE (application_id, id),
    CHECK ((scope = 'family_member') = (member_id IS NOT NULL)),
    CHECK ((kind = 'document') = (document_type IS NOT NULL)),
    FOREIGN KEY (application_id, ruleset_id) REFERENCES checklists (application_id, ruleset_id)
        ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (application_id, member_id) REFERENCES application_members (application_id, id),
    FOREIGN KEY (ruleset_id, rule_id, source_id) REFERENCES rules (ruleset_id, id, source_id)
);

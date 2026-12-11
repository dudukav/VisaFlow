CREATE TABLE documents (
    id uuid PRIMARY KEY,
    application_id uuid NOT NULL,
    checklist_item_id uuid NOT NULL,
    member_id uuid,
    document_type text NOT NULL CHECK (document_type IN (
        'visa_application_form', 'employment_certificate', 'bank_statement'
    )),
    object_key text NOT NULL UNIQUE,
    content_type text NOT NULL CHECK (content_type = 'application/pdf'),
    size_bytes bigint NOT NULL CHECK (size_bytes BETWEEN 1 AND 15728640),
    status text NOT NULL CHECK (status IN (
        'awaiting_upload', 'queued', 'processing', 'awaiting_confirmation', 'ready',
        'rejected', 'failed', 'superseded', 'deletion_pending', 'deleted'
    )),
    ocr_outcome text CHECK (ocr_outcome IN ('succeeded', 'partial', 'failed')),
    ocr_engine_version text,
    rejection_code text,
    failure_code text,
    retry_count integer NOT NULL DEFAULT 0 CHECK (retry_count >= 0),
    supersedes_document_id uuid CHECK (supersedes_document_id <> id),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (application_id, id),
    FOREIGN KEY (application_id, checklist_item_id) REFERENCES checklist_items (application_id, id),
    FOREIGN KEY (application_id, member_id) REFERENCES application_members (application_id, id),
    FOREIGN KEY (application_id, supersedes_document_id) REFERENCES documents (application_id, id)
);

CREATE INDEX documents_checklist_item_idx ON documents (checklist_item_id);

CREATE TABLE document_field_drafts (
    document_id uuid PRIMARY KEY REFERENCES documents (id) ON DELETE CASCADE,
    revision integer NOT NULL CHECK (revision > 0),
    fields jsonb NOT NULL CHECK (jsonb_typeof(fields) = 'array'),
    saved_at timestamptz NOT NULL,
    confirmed_at timestamptz
);

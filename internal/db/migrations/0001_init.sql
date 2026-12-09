CREATE TABLE api_tokens (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name          text NOT NULL,
    token_sha256  text NOT NULL UNIQUE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_used_at  timestamptz,
    revoked_at    timestamptz
);

CREATE TABLE pages (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug               text NOT NULL UNIQUE,
    is_public          boolean NOT NULL DEFAULT false,
    latest_version_id  uuid,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE page_versions (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    page_id       uuid NOT NULL REFERENCES pages(id),
    version       text NOT NULL,
    title         text NOT NULL,
    html_size     bigint NOT NULL,
    html_sha256   text NOT NULL,
    md_source     text NOT NULL CHECK (md_source IN ('agent', 'converted')),
    search        tsvector NOT NULL,
    api_token_id  uuid REFERENCES api_tokens(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (page_id, version)
);

CREATE INDEX page_versions_search_idx ON page_versions USING gin (search);

ALTER TABLE pages
    ADD CONSTRAINT pages_latest_version_fk
    FOREIGN KEY (latest_version_id) REFERENCES page_versions(id);

# Architecture

This document describes how Pressroom is built: its components, the data model, how
files are laid out in storage, and the URL scheme. It is a design document; parts of it
are not implemented yet.

## Goals and constraints

- **Self-hosted, no cloud lock-in.** Runs anywhere Docker Compose runs. The first
  deployment target is a single VPS.
- **Private by default.** Readers sign in with the company's OIDC provider. A page can be
  marked public, one page at a time.
- **Agents are first-class readers.** Every page has a markdown version, and agents
  search and read pages over MCP.
- **Immutable versions.** A publish never overwrites a file.
- **Agent JavaScript stays away from user sessions.** Page content is served from a
  separate domain that carries no session.
- **No in-browser editing.**

## Components

```
               app.example.com                     pages.example.com
          (reader UI, API, MCP, login)          (page content, no session)
                       \                               /
                        +---------- Caddy (TLS) ------+
                                       |
                              Pressroom (Go service)
                              /                    \
                       Postgres                S3-compatible storage
              (metadata, full-text search)    (HTML + markdown files)
```

| Component | Role |
|---|---|
| Pressroom (Go, single binary) | Publish API, MCP server, reader UI, OIDC login, page content serving. Routes by `Host` header: one process serves both domains. |
| Postgres | Pages, versions, API tokens, full-text search index. Source of truth for which version is "latest". |
| S3-compatible storage | Immutable HTML and markdown files. SeaweedFS (default for self-hosting), DigitalOcean Spaces, Cloudflare R2 or AWS S3, set by configuration (endpoint, region, bucket, credentials, path-style flag). |
| Caddy | TLS certificates and reverse proxy for both hostnames to the Go service. |

The bucket is never exposed directly. All content goes through the Go service, which
checks access and sets security headers. This also keeps behaviour identical across
storage providers.

## Data model (Postgres)

```sql
CREATE TABLE pages (
    id                 uuid PRIMARY KEY,
    slug               text NOT NULL UNIQUE,      -- immutable once created
    is_public          boolean NOT NULL DEFAULT false,
    latest_version_id  uuid,                      -- FK to page_versions, set after first version
    created_at         timestamptz NOT NULL,
    updated_at         timestamptz NOT NULL
);

CREATE TABLE page_versions (
    id            uuid PRIMARY KEY,
    page_id       uuid NOT NULL REFERENCES pages(id),
    version       text NOT NULL,                  -- UTC timestamp key, see below
    title         text NOT NULL,
    html_size     bigint NOT NULL,
    html_sha256   text NOT NULL,
    md_source     text NOT NULL,                  -- 'agent' or 'converted'
    search        tsvector NOT NULL,              -- title (weight A) + markdown text (weight B)
    api_token_id  uuid REFERENCES api_tokens(id),
    created_at    timestamptz NOT NULL,
    UNIQUE (page_id, version)
);
CREATE INDEX page_versions_search_idx ON page_versions USING gin (search);

CREATE TABLE api_tokens (
    id            uuid PRIMARY KEY,
    name          text NOT NULL,                  -- e.g. "claude-code-research"
    token_sha256  text NOT NULL UNIQUE,           -- the token itself is shown once, never stored
    created_at    timestamptz NOT NULL,
    last_used_at  timestamptz,
    revoked_at    timestamptz
);
```

Notes:

- **Title lives on the version**, because a republish can change it. A page's title is its
  latest version's title.
- **Search covers latest versions only**: queries join `pages.latest_version_id` to
  `page_versions` and match `search`. Old versions are kept but not searched.
- **No users table.** Readers are identified by their OIDC claims in a signed session
  cookie. API tokens are the only stored credentials.
- Tokens are created from the CLI (`pressroom token create --name ...`) and printed once.
  There is no admin UI at first.

## Versions and storage layout

### Version keys

A version key is the publish time in UTC, ISO 8601 basic format with microseconds:

```
20261206T191851.123456Z
```

It sorts lexically in time order and needs no escaping in URLs or object keys. Publishes
to the same page are serialized (see the publish flow), and a new key is always later than
the page's latest one: if the clock gives the same or an earlier time, the key is the
latest one plus one microsecond. So a key is never reused and an object is never
overwritten. The `UNIQUE (page_id, version)` constraint is a final guard.

### Object keys

```
pages/<slug>/<version>.html
pages/<slug>/<version>.md
```

Example: `pages/q3-sales-report/20261206T191851.123456Z.html`.

Objects are written once and never overwritten or modified. Slugs cannot be renamed, so
keys stay valid.

### Latest pointer

The "latest" pointer is `pages.latest_version_id` in Postgres. There is no "latest"
object in storage, so storage only ever receives new keys.

### Publish flow (write new, then point)

1. Authenticate the API token.
2. Validate the slug (`[a-z0-9-]`, 1–100 chars, starts with a letter or digit) and the
   HTML size limit.
3. Produce the markdown: use the agent's markdown if sent, otherwise convert the HTML.
4. Begin a transaction and take a transaction-scoped advisory lock on the slug, so
   publishes to the same page run one at a time. Different pages don't block each other.
5. Generate the version key (later than the page's current latest).
6. Write `<version>.html` and `<version>.md` to storage.
7. In the same transaction: create the page row if the slug is new (private by default),
   insert the version row, set `latest_version_id` to it, commit.
8. Return the page URL.

If the service fails between steps 6 and 7, the files are orphaned but nothing points to
them; readers never see a half-written version. A periodic cleanup can delete objects with
no matching version row.

Any valid API token may publish to any slug, including updating a page another agent
created. Pressroom assumes trust inside the company; per-token permissions can come later.

## Domains and access

Two hostnames, both proxied by Caddy to the same Go service:

- **App domain** (`app.example.com`): reader UI, publish API, MCP endpoint, login. The
  session cookie is set here as host-only (no `Domain` attribute), `HttpOnly`, `Secure`,
  `SameSite=Lax`.
- **Pages domain** (`pages.example.com`): raw page content only. No cookies are ever set
  or read here.

Because the session cookie is host-only, the two can be sibling subdomains of the same
parent (`app.` and `pages.`): the browser never sends the app cookie to the pages domain.

### Private pages: signed content URLs

A private page is shown in the app as a wrapper (title, version history, public toggle)
with the content in an `<iframe>` pointing at the pages domain. Because the pages domain
has no session, the app gives the iframe a short-lived signed URL:

```
https://pages.example.com/c/<slug>/<version>?exp=<unix time>&sig=<HMAC-SHA256>
```

The signature covers slug, version and expiry, with a server secret. The pages domain
checks the signature and expiry and serves the HTML. Expiry is short (minutes), so a
leaked link stops working soon.

Extra defences on content responses:

- iframe `sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"` (no
  `allow-same-origin`), so page scripts run in an opaque origin.
- `Content-Security-Policy: frame-ancestors https://app.example.com` for private content.
- `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.

### Public pages

When `is_public` is true, the page's latest version is served without login or signature:

```
https://pages.example.com/public/<slug>
```

Turning the flag off takes effect immediately, because content is served live by the
service (responses use `Cache-Control: no-store`, or a short max-age if caching is added
later). Only the latest version is public; old versions stay private.

## URL scheme

### App domain

| Method & path | Auth | Purpose |
|---|---|---|
| `GET /` | session | Index of pages, most recently updated first |
| `GET /search?q=` | session | Full-text search |
| `GET /p/<slug>` | session | Latest version of a page |
| `GET /p/<slug>/versions` | session | Version history |
| `GET /p/<slug>/v/<version>` | session | A specific version |
| `GET /auth/login`, `GET /auth/callback`, `POST /auth/logout` | — | OIDC login flow |
| `PUT /api/v1/pages/<slug>` | API token | Publish a new version (creates the page if new). Body: `title`, `html`, optional `markdown`. Returns the page URL and version key. |
| `GET /api/v1/pages/<slug>` | API token | Page metadata and version list |
| `PATCH /api/v1/pages/<slug>` | API token | Set `public: true/false` |
| `POST /mcp` | API token | MCP endpoint (Streamable HTTP) |
| `GET /healthz` | — | Liveness: Postgres and storage reachable |

`PUT` is used for publishing because the client names the resource (the slug) and every
call has the same effect on it: a new latest version.

### Pages domain

| Path | Auth | Purpose |
|---|---|---|
| `GET /c/<slug>/<version>?exp=&sig=` | signature | Content of a private page version (HTML) |
| `GET /public/<slug>` | none, page must be public | Latest version of a public page (HTML) |

Everything else on the pages domain returns 404.

## MCP

The MCP endpoint uses the official Go MCP SDK and the same API tokens as the publish API.

| Tool | Input | Output |
|---|---|---|
| `publish_page` | `slug`, `title`, `html`, optional `markdown` | page URL, version key |
| `search_pages` | `query`, optional `limit` | list of slug, title, updated time, URL |
| `read_page` | `slug`, optional `version` | the markdown version, plus title and version key |

## Configuration

All configuration comes from environment variables, so the same image runs on a VPS,
locally or anywhere else:

- App and pages base URLs
- Postgres connection URL
- Storage: endpoint, region, bucket, access key, secret key, path-style flag
- OIDC: issuer URL, client ID, client secret, allowed email domains
- Secrets for session cookies and content URL signatures

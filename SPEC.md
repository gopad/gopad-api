# Gopad: Specification

Status: **draft / living document**. Gopad has no stable release yet and
breaking changes are expected until the first one.

This file defines what Gopad is, what it is not, and how it is built. It is the
reference for intent and architecture. Rules for working in the repository
(commands, tooling, conventions) are in [AGENTS.md][agents].

If the code and this file disagree, do not pick silently: open an issue labelled
`decision` and take the most conservative, reversible option meanwhile. Items
marked `[VERIFY]` are claims about external software that must be checked
against upstream documentation before anything is built on them.

## Contents

1. Vision, goals and non-goals
2. Repositories and binaries
3. Architecture at a glance
4. Pluggable components
5. Authentication
6. Authorization
7. Job queue and realtime
8. Storage: database and files
9. API conventions
10. Frontend
11. Internationalisation
12. Rate limiting
13. Observability
14. Configuration
15. Deployment
16. Local development
17. Security model
18. Testing and quality
19. Decisions
20. Open questions

---

## 1. Vision, goals and non-goals

### 1.1 Vision

Gopad is a collaborative writing application focused on **Markdown**. It is a
**lightweight alternative to Etherpad** with a Go backend: people write and
format documents together in the browser, Markdown is a first-class format, and
the whole stack is small, fast and trivial to run (one static binary, low memory
use, no Node.js runtime on the server) while still able to scale when it has to.

### 1.2 Design pillars

1. **One binary.** The API, the web interface and every default dependency run
   from a single static binary. A single `gopad-api` process with SQLite and a
   local directory is a complete, working installation.
2. **Embedded by default, replaceable by configuration.** Every supporting
   service (authorization, identity, job queue, file storage, database) has an
   embedded default for small setups and an external drop-in for production
   scale and high availability. The application code does not change between the
   two, only configuration does.
3. **Do not reinvent solved problems.** Authentication belongs to an identity
   provider, authorization to a relationship-based engine, queues to a message
   system. Gopad integrates them and does not implement its own.
4. **Contract first.** `openapi/v1.yaml` is the single source of truth for the
   API. Server stubs and the TypeScript client are generated from it, and the
   CLI and the language SDKs are generated or written against the same contract.
5. **Lightweight.** Small footprint and fast start are explicit goals: a default
   install must stay comfortable on a small VM or a Raspberry Pi, and embedded
   components must not make the idle process heavy.
6. **Server authoritative.** Clients hold no trusted state. Every operation is
   authorized on the server.
7. **International from the start.** Frontend and backend are localised, German
   and English being the first two languages.

### 1.3 Goals

- Real-time collaborative Markdown editing with live preview.
- Workspaces and documents with fine-grained sharing (owner, editor, commenter,
  viewer) for people and groups.
- Single sign-on through any OIDC provider.
- Attachments and uploads on the local filesystem or S3-compatible storage.
- Run as one process on a laptop or Raspberry Pi, and as a replicated, highly
  available deployment on Kubernetes, from the same artifact.
- Operable: health, metrics, structured logs, a Helm chart, sensible defaults.

### 1.4 Non-goals

- **No own authentication.** Gopad stores no passwords, offers no local login,
  no password reset, no MFA and no social-login code. That is the job of the
  identity provider (§5).
- No own authorization engine. Permissions are relationships in OpenFGA (§6).
- No WYSIWYG-only editing that hides the Markdown source.
- No second API style. REST described by OpenAPI only.
- No inline calls to slow or unreliable external systems from request handlers
  when a job can do it (§7).
- The CLI and the language SDKs are not part of this repository (§2).

### 1.5 Glossary

| Term                         | Meaning                                                                                     |
| ---------------------------- | ------------------------------------------------------------------------------------------- |
| **Identity provider (IdP)**  | The OIDC server that authenticates people: the embedded Dex by default, or an external one. |
| **Subject**                  | The stable `iss` + `sub` pair of an authenticated identity; maps to exactly one Gopad user. |
| **Workspace**                | A container that holds documents and members; the main sharing and tenancy boundary.        |
| **Document**                 | A Markdown text with metadata and history.                                                  |
| **Relationship tuple**       | An OpenFGA fact such as `user:42 editor document:7`.                                        |
| **Job**                      | A unit of background work delivered through the queue.                                      |
| **Driver**                   | A replaceable implementation of an internal interface (queue, upload, rate limiter, …).     |
| **Embedded / external mode** | Whether a service runs inside the Gopad process or is reached over the network.             |

---

## 2. Repositories and binaries

| Repository             | Content                                                                                           |
| ---------------------- | ------------------------------------------------------------------------------------------------- |
| `gopad-api` (this one) | Backend, embedded web interface, OpenAPI contract, migrations, Helm chart, example configuration. |
| CLI repository         | The `gopad` command-line client. Uses the OpenAPI contract and the OIDC device flow.              |
| SDK repositories       | One per language (generated from `openapi/v1.yaml`, plus hand-written conveniences).              |

This repository builds a single binary:

| Binary      | Entry point     | Role                                                                                                                        |
| ----------- | --------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `gopad-api` | `cmd/gopad-api` | REST API, embedded Vue frontend, and the embedded components of §4 (OpenFGA, Dex, queue). Also runs the background workers. |

Roles of one binary are selected by sub-commands and flags so that a scaled
deployment can run the same image as API replicas and as dedicated workers
(`gopad-api server`, `gopad-api worker`, `gopad-api all` as the default).
`[VERIFY]` exact command names against `pkg/command`.

The contract between this repository and the others is `openapi/v1.yaml`.
Breaking changes to it are checked in CI (e.g. with `oasdiff`).

---

## 3. Architecture at a glance

```text
 browser / CLI / SDK
        │  OIDC login (code flow, device flow) → access token (JWT)
        ▼
 ┌──────────────────────────────  gopad-api  ──────────────────────────────┐
 │  router (chi) ── middleware: logging, metrics, rate limit, authn, authz  │
 │      │                                                                   │
 │      ├─ handlers ── store (bun) ───────────────► database                │
 │      │      │                                    (sqlite / mysql /       │
 │      │      │                                     mariadb / postgres)    │
 │      │      ├─ authz client ───► OpenFGA  [embedded │ external]          │
 │      │      ├─ upload driver ──► local fs │ S3 / RustFS                  │
 │      │      └─ enqueue job ────► queue    [embedded NATS │ NATS] │
 │      │                                          │                        │
 │      └─ realtime (websocket) ◄── pub/sub ───────┤                        │
 │                                                 ▼                        │
 │  workers: cleanup, thumbnails, export, mail, tuple sync, …               │
 │                                                                          │
 │  /auth/*  ──► Dex [embedded │ any external OIDC provider]                │
 │  embedded SPA (Vue 3) served from the binary                             │
 └──────────────────────────────────────────────────────────────────────────┘
```

### 3.1 Rules that shape everything

1. **The database is the truth** for application data. OpenFGA holds only
   authorization relationships; they are derived from application data and can
   be rebuilt from it (§6.4).
2. **Authentication is delegated.** A request carries an OIDC token that Gopad
   validates against the configured issuer, or a Gopad access token that a
   signed-in user created earlier (§5.6). Either maps to exactly one user. No
   passwords, no other credential type (§5).
3. **Authorization is a single call.** Every operation in the OpenAPI document
   declares what it requires (`x-authz`); one function enforces it and fails
   closed. No inline role checks in handlers.
4. **Slow or fallible work is a job.** Mail, conversions, cleanup and anything
   that talks to a third party runs in workers with retries (§7).
5. **Every driver has an in-process default** and an external alternative. The
   defaults are correct for one replica only; the documentation and startup logs
   say so explicitly (§4.2).
6. **Contract first.** Edit the OpenAPI document, regenerate, then implement.
7. **Configuration, not forks.** Behaviour differences between small and large
   deployments are configuration values, not build variants.

---

## 4. Pluggable components

### 4.1 Overview

| Concern          | Embedded default (single replica)      | External alternatives                                              | Selector                                                                       |
| ---------------- | -------------------------------------- | ------------------------------------------------------------------ | ------------------------------------------------------------------------------ |
| Authorization    | OpenFGA, in-process                    | External OpenFGA server (gRPC/HTTP)                                | `authz.mode` = `embedded` \| `external` (embedded datastore by `authz.driver`) |
| Authentication   | Dex, in-process                        | Keycloak, Authentik, Kanidm, Microsoft Entra ID (native), any OIDC | `auth.mode` = `embedded` \| `external` (Entra ID is a provider driver, §5.4)   |
| Job queue        | NATS JetStream, in-process, file store | External NATS                                                      | `queue.driver` = `embedded` \| `nats`                                          |
| Database         | SQLite                                 | PostgreSQL, MySQL, MariaDB                                         | `database.driver`                                                              |
| Files            | Local filesystem                       | S3 API: AWS S3, RustFS, MinIO-compatible                           | `upload.driver` = `file` \| `s3`                                               |
| Rate limiter     | In-memory                              | Redis                                                              | `ratelimit.driver` = `memory` \| `redis`                                       |
| Realtime fan-out | In-process hub                         | Through the queue backend's pub/sub                                | follows `queue.driver`                                                         |

Shape of the selectors: every concern has one `driver` (or `mode`/`store`) key
plus the connection keys of its external alternative (`address`, `username`,
`password`, `token`, `tls.*`), so the same vocabulary applies to every section.
External settings win over embedded defaults; embedded components are enabled by
the absence of external settings.

### 4.2 Single replica versus scaled

The embedded defaults keep their state inside the process or on its local disk.
That is a feature for small installs and a hard limit for scaled ones:

| Topology            | Allowed combination                                                                                                                                                                                                                                                                                                                                                     |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Single replica**  | Everything embedded, SQLite or an external database, local filesystem.                                                                                                                                                                                                                                                                                                  |
| **Replicated / HA** | External database (PostgreSQL, MariaDB or MySQL), external queue (NATS or Redis), shared storage (S3), and either an external OpenFGA or the embedded one on the shared database. The identity provider is external, or Dex runs on the shared database (it always does). The embedded queue is not allowed (its state is local to one node). Rate limiting uses Redis. |

The server **refuses to start**, with one clear message per problem, when it is
configured for more than one replica **and** uses a single-node component:
`database.driver=sqlite3`, embedded OpenFGA on SQLite, `queue.driver=embedded`,
and (as a warning, because it cannot be detected) `upload.driver=file` on a
non-shared volume. Kubernetes' replica count is not visible to the process, so
the chart sets `server.replicas` (environment `GOPAD_API_SERVER_REPLICAS`) and
the check uses it.

### 4.3 Embedded OpenFGA

OpenFGA is written in Go and is **embedded as a library**: Gopad imports the
OpenFGA server packages and runs them inside its own process. No child process,
no sidecar binary. Calls from the application go through the in-process server
(or a loopback-only gRPC listener where the library requires one), nothing is
exposed publicly, and the store configuration is the one of the main
application:

- by default the same engine and server as the application database, in a
  separate database or schema name where the engine supports it, so a shared
  deployment needs one database server only; with SQLite it is a separate file
  (`storage/authz.sqlite3`). `authz.mode` selects `embedded` or `external`; the
  embedded datastore is chosen by `authz.driver` (`sqlite3`, `postgres`,
  `mysql`, `mariadb`) and connection keys that mirror `database.*`, empty
  meaning the main database; migrations run by Gopad at start unless
  `database.migrate` is false, then `gopad-api database migrate` runs them;
- a **store** and the **authorization model** are created at first start if
  absent and the model is upgraded on a Gopad upgrade (a new, immutable model
  version is written and the active version id is recorded).

`[VERIFY]` the supported embedding API and its stability in the pinned OpenFGA
version.

**MariaDB patch.** OpenFGA's MySQL migrations fail on MariaDB. Policy:

1. Embedded OpenFGA on MariaDB is **supported only with the patch set**; SQLite
   and PostgreSQL are the reference datastores.
2. The fix is carried as a list of statement replacements in
   `pkg/authz/migrations.go` (`mysqlPatches`). At start the embedded engine
   takes the MySQL migrations that the pinned OpenFGA module embeds, applies the
   list in memory and runs the result with the same tool and version table.
   There is no fork, no `replace` and no copied SQL; a statement that is not
   found exactly once is an error, so CI fails when a patch stops applying.
3. Every patch is sent upstream and links its issue or PR; the patch is
   **dropped** as soon as a release contains the fix.
4. CI runs the embedded OpenFGA tests against SQLite, PostgreSQL and MariaDB
   (`task be:test:authz DRIVER=…`). An external OpenFGA on MariaDB is the
   operator's responsibility.

### 4.4 Embedded Dex

Dex is also written in Go and is **embedded as a library**: Gopad imports Dex's
server package, builds its configuration from the `auth.dex` settings and mounts
its HTTP handler into the Gopad router. No child process and no second listener.
Embedded Dex is the default identity provider and provides:

- a **connector** layer that federates upstream systems (LDAP, GitHub, GitLab,
  Google, Microsoft, generic OIDC/SAML, …) so that a small installation gets SSO
  without a separate server;
- optional **static users and passwords** (`auth.dex.static_users`) for
  development and tiny installs, only with `auth.dex.development: true` or when
  explicitly enabled, with a loud warning. They live in Dex, not in Gopad
  (§5.1);
- OIDC discovery, JWKS and the standard endpoints, mounted under
  `{server.root}/dex` of the Gopad listener, so the issuer is
  `{server.host}/dex`. Gopad registers itself as the public client `web`
  (authorization code with PKCE, no secret) (the public client `web`);
- login pages branded by the project: the product name, logo and favicon are
  fixed and embedded in the binary (`pkg/authn/dex/web.go`,
  `pkg/authn/dex/brand/`), served from the Dex mount at `theme/logo.svg` and
  `theme/favicon.svg`, with no setting for them.

**How users get into Gopad in embedded mode.** With `auth.dex.local_users`
(default `true`) Dex's built-in password connector (`enablePasswordDB`) holds
the **credentials and does the authentication** for local users; Gopad manages
those entries through Dex's own API **in process** (no gRPC listener) and keeps
only the user record (profile, `active`, groups, tuples, tokens). Connector
users keep their identity upstream and reach Gopad as claims or SCIM records.
The full split, the linking rules and the lifecycle are in the baseline of the
configuration reference (**Users and Dex**).

Dex keeps clients, refresh tokens, sessions and signing keys in the **same
database as Gopad**, always. `pkg/authn/dex/store` implements Dex's whole
`storage.Storage` interface on bun for SQLite, PostgreSQL and MariaDB, on one
table `dex_objects` (kind, id, JSON data, expiry, version) that a normal
migration creates. It needs no driver of its own and no CGO, so the static
`CGO_ENABLED=0` binary supports every database. Updates compare a version and
run again when they lost against a concurrent one. Signing keys rotate and are
shared across replicas through that table. Dex's own conformance suite
(`storage/conformance`) runs against the store on SQLite, PostgreSQL and
MariaDB; a Dex update that changes the `Storage` interface breaks the build on
purpose and the suite must pass again before it is merged.

### 4.5 Driver design

Each driver sits behind a small Go interface in its own package (`pkg/queue`,
`pkg/upload`, `pkg/ratelimit`, …) with:

- a constructor chosen by configuration;
- a mock in `mock.go` for tests;
- a shared contract test suite that every implementation must pass.

Embedded variants must not be second-class: they use the same interface and the
same suite.

---

## 5. Authentication

### 5.1 Principle

Gopad **does not authenticate people**. It never sees or stores a password, has
no login form, no password reset and no MFA. People prove who they are to an
OIDC issuer (the embedded Dex by default) and Gopad verifies what the issuer
signed.

Two kinds of credential reach the API, and only these two:

1. an **OIDC token** issued by the configured issuer (people, and machines using
   the IdP's client credentials);
2. a Gopad **access token** (§5.6): an opaque, revocable, scoped credential that
   a signed-in person creates for scripts, the CLI and SDKs. It identifies an
   existing user, it never proves a password and it cannot be created without a
   prior OIDC sign-in.

The local login, the Gopad-issued session JWTs and the `redirect` token kind are
gone (§19, D6, D20). Personal access tokens (§5.6) replace the unlimited
`/profile/token` JWT.

### 5.2 Package `pkg/authn`: kept, narrowed

`pkg/authn` stays as the **single relying-party layer** of the application.
Today it implements OAuth2/OIDC client code per provider (EntraID, Google,
GitHub, Gitea, GitLab, generic OIDC), each with its own claim extraction. With
Dex embedded, most of that is Dex's job, so the package is reshaped rather than
extended:

| Part                                                                                   | Fate                                                                                                                                                               |
| -------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Generic OIDC provider (discovery, code flow with PKCE, ID token and JWKS verification) | **Kept**, becomes the one code path. The embedded Dex is simply the default issuer.                                                                                |
| EntraID provider                                                                       | **Kept** as the native, Dex-free option (§5.4): tenant-aware issuer, v1/v2 tokens, `oid`/`tid`, group overage.                                                     |
| Google, GitHub, Gitea, GitLab drivers                                                  | **Removed from Gopad, provided by Dex connectors.** These are plain OAuth2 (no verifiable ID token for GitHub/Gitea), so they only make sense behind a broker.     |
| `User` claim struct and claim-to-user mapping                                          | **Kept**, extended with locale, groups and `email_verified`.                                                                                                       |
| `config/auth.yml` provider list                                                        | Stays as the file for **external** issuers (`auth.config`); Dex connectors are configured under `auth.dex.connectors` (a file of plain Dex connector definitions). |

Result: one verifier for every issuer, a native Entra path where it pays off,
and no duplicated provider zoo next to Dex. Existing provider config files get a
documented conversion to Dex connector config.

### 5.3 Flows

| Client           | Flow                                                                                                                                                                                                                                                                                                                   |
| ---------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Web UI           | The SPA is the public client `web` and runs the authorization code flow with PKCE against the issuer, scopes `openid profile email groups offline_access`; `GET /auth/config` (public) tells it the issuers, the client id and the scopes. It sends the token it got as bearer token, Gopad holds no session. See §20. |
| CLI              | OIDC device authorization flow, then optionally exchanges the session for an access token (§5.6) so that it does not depend on short-lived OIDC tokens.                                                                                                                                                                |
| SDKs, automation | An access token (§5.6), or OIDC client credentials of an IdP service account.                                                                                                                                                                                                                                          |

The contract declares exactly two security schemes, `Bearer`
(`Authorization: Bearer <credential>`) and `Header` (`X-API-Key: <credential>`);
both carry the same two kinds of credential. There is no `Basic` scheme: a
password cannot be checked by Gopad or an external issuer (D6), so it is never
accepted. The API accepts `Authorization: Bearer <credential>`. Gopad tells the
two kinds apart by prefix (access tokens start with `gpt_`); everything else is
treated as a JWT of one of the configured issuers and validated through JWKS
(cached, refreshed on unknown `kid`), `iss`, `aud`, `exp`, `nbf` and an
algorithm allow-list, with bounded clock skew.

### 5.4 Providers

| `auth.mode` / driver         | Notes                                                                                                                                  |
| ---------------------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `embedded` (default)         | Dex in process (§4.4), connectors under `auth.dex.connectors`.                                                                         |
| `external`, driver `oidc`    | No Dex. Any compliant issuer listed in `auth.config`: Keycloak, Authentik, Kanidm, an external Dex, Google, …                          |
| `external`, driver `entraid` | **Native Microsoft Entra ID** through `pkg/authn`, without Dex in between. First class because generic OIDC does not cover its quirks. |

A deployment may combine the embedded Dex with additional external providers.

Several issuers can be active at the same time (for example Dex for guests and
Entra for staff). Users are keyed by (`iss`, `sub`), so the same person coming
through two issuers is two logins until they are linked (§5.5).

### 5.5 Users, SCIM pre-provisioning and linking

**SCIM 2.0** (`pkg/scim`, kept) lets an IdP create, update and deactivate users
and groups **before anybody signs in**. SCIM is provisioning, not
authentication: it has its own bearer credential (a token of kind `scim`, §5.6),
configured per IdP, and it can only touch users and groups.

A provisioned user is a **pending** user: it has a SCIM `externalId`, a
`userName`, an e-mail and group memberships, and no (`iss`, `sub`) yet. Group
memberships exist as tuples from the start (§6.3), so shares to a group work
before the first login.

At the first OIDC sign-in the token is matched to a pending user by a configured
ordered rule list (`auth.link_by`, default `sub,email` for external issuers and
`email` through embedded Dex, whose `sub` is opaque):

| Rule       | Matches                                                       | Use                                                                                                    |
| ---------- | ------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| `sub`      | SCIM `externalId` equals the token `sub` (or `oid` for Entra) | Preferred; exact, what Entra, Keycloak and Authentik can send.                                         |
| `email`    | verified e-mail equals the SCIM e-mail                        | Convenient; accepted **only** when `email_verified` is true and the issuer is flagged `trusted_email`. |
| `username` | `preferred_username` equals SCIM `userName`                   | Embedded Dex without a verified e-mail.                                                                |
| `upn`      | UPN equals SCIM `userName`                                    | Entra and AD setups.                                                                                   |

On a match the (`iss`, `sub`) is attached to the pending user and it becomes
active. No match: the user is created just in time, or the login is refused when
`auth.provision` is `require-preprovisioned` (the other value is `allow`, the
default). A sign-in for a user deactivated through SCIM is rejected immediately,
independent of the IdP session.

Other user rules:

- Profile fields (name, e-mail, avatar claim, locale) are refreshed from claims
  at sign-in; e-mail is never the identifier after linking.
- Group membership from a `groups` claim is optional and, when used, is
  reconciled into tuples like SCIM groups. A group has a `source` (`scim`,
  `claim`, `local`) and each source only manages its own groups.
- Platform administrators are defined by IdP group or claim (`admin.groups`) or,
  for bootstrap, configured `admin.subjects` and `admin.emails`. The bootstrap
  admin is a local Dex user created from `admin.*` (`admin.password_policy`, see
  Users and Dex); the password lives in Dex, not in Gopad.

### 5.6 Access tokens

Access tokens are how scripts, CI, the CLI, SDKs and SCIM clients authenticate
without an interactive IdP session.

- **Format:** `gpt_<kind>_<random><checksum>`: the prefix `gpt_` lets secret
  scanners find a leaked token, the kind is `pat` (personal) or `sat` (service
  account), the random part is 32 characters and the checksum (CRC-32 in base
  62, 6 characters) lets the server refuse a mistyped token before any lookup.
  Only the **SHA-256 hash** and a short non-secret display prefix (for example
  `gpt_pat_AbCd`) are stored in `user_tokens`; the secret is shown once at
  creation and is never part of a list, a log line, a trace attribute, a metric
  label or an error. The hash is compared in constant time.
- **Kinds:** personal tokens act as their owner and are created by that user at
  `/profile/tokens`. **Service accounts** are users with `kind=service`: no
  password, no IdP identity, they cannot sign in and they are not listed with
  the people. Platform admins manage them at `/service-accounts` and their
  tokens at `/service-accounts/{id}/tokens`. They exist in the authorization
  model like any user (`user:<id>`). The SCIM client does not use an access
  token: it authenticates with the static secret `scim.token`.
- **Properties:** name, owner, scope `read` or `write`, expiry (the longest
  lifetime is `auth.token.max_lifetime`, default one year, and also the default
  expiry), `last_used_at` (written at most once a minute per token),
  `revoked_at`.
- **Authorization:** `Authorization: Bearer gpt_...` (or the `X-API-Key` header)
  resolves to the owner, the request is authorized as `user:<owner>` through
  `x-authz` exactly like a session, evaluated live at every request, so a token
  never exceeds its owner and loses a right the moment the owner does. The scope
  `read` narrows it further: only `GET`, `HEAD` and `OPTIONS`. An expired or
  revoked token, an unknown one and one whose owner is inactive (deactivated by
  an admin or through SCIM) all answer `401` without a reason. Deactivating or
  deleting a service account revokes its tokens.
- **Management:** only with a session of a signed in person: a request that was
  authenticated by an access token cannot create, revoke or otherwise change
  tokens or service accounts (`403`, `x-authz` `session: true`). Revocation is
  immediate.
- **Headless bootstrap:** `gopad-api token create` writes a token straight to
  the database, so scripts (Terraform, Ansible) can start without the web
  interface and without a service account. It works while the server runs, uses
  the same service layer as the API and prints only the token to stdout (logs go
  to stderr, the token is never logged). `--user` defaults to `admin.username`,
  `--name`, `--scope read|write` (default `write`) and `--expires` (capped by
  `auth.token.max_lifetime`, which is also the default). `token list` shows the
  tokens of a user without secrets, `token revoke <id>` ends one at once.
  Example:
  `export GOPAD_TOKEN=$(gopad-api token create --name ci --scope write)`.
- **Hygiene:** the log, trace and metric key of a token request is the token id
  (`auth.token_id` on the span), never the token. Audit events and rate limiting
  of failed verifications follow with the rate limiter (§12).

`pkg/token` holds the access token format (`access.go`). There is no JWT of
Gopad itself.

---

## 6. Authorization

### 6.1 Model

Authorization is **relationship based** and evaluated by OpenFGA. The
application declares what is checked, OpenFGA answers yes or no.

The model is `pkg/authz/model.fga`; the DSL below is that file. Every shareable
type has the same three relations, each one implying the next: `owner` implies
`admin`, and `admin` implies `user`. A grant goes to a single user or to all
members of a group (`group#user`). Groups use the same three relations for their
members, which matches the `perm` of `user_groups` (`owner`, `admin`, `user`). A
document belongs to a workspace (`parent`) and inherits what the workspace
grants, and can be shared on its own in addition.

```text
model
  schema 1.1

type user

type group
  relations
    define owner: [user]
    define admin: [user] or owner
    define user: [user] or admin

type workspace
  relations
    define owner: [user, group#user]
    define admin: [user, group#user] or owner
    define user: [user, group#user] or admin

type document
  relations
    define parent: [workspace]
    define owner: [user, group#user] or owner from parent
    define admin: [user, group#user] or owner or admin from parent
    define user: [user, group#user] or admin or user from parent
```

Reading the relations as roles: `owner` manages the object and its sharing,
`admin` edits and shares, `user` reads. Finer roles (commenter, viewer) are
added as relations when the product needs them, as a new model version.
`workspace` and `document` have their tables and a first CRUD skeleton (see
D28); the types were in the model ahead of them, so the first tuples needed no
model change. Platform administrators are not tuples, they come from `admin.*`
in the configuration.

The package `pkg/authz` is the only importer of OpenFGA. It offers one `Checker`
interface (`Check`, `Write`, `Delete`, `Read`, `ReadByUser`, `ListObjects`,
`ReadAll`, `Ready`, `Close`) with an embedded engine (in-process OpenFGA on
SQLite, MySQL, MariaDB or PostgreSQL) and an external engine (a remote OpenFGA
over the SDK, with `authz.tls.*`). Both find or create the store `gopad` by
name, reuse the newest model when it equals the compiled one and write a new
version otherwise. `gopad-api authz migrate` copies all tuples from one backend
to another (see `AGENTS.md`); it is how `authz.mode` or the embedded datastore
is changed without losing data.

The model file lives in the repository (`pkg/authz/model.fga`) and is versioned
with the code; `pkg/authz` tests run the engine against it.

### 6.2 Enforcement

One order, in this sequence: authenticate (401), the `session` rule (403 for an
access token), the read scope of a token (403), refuse a non-admin on a platform
object (403, before anything is loaded), load the records of the path through
the loader (404; a path may name a record by slug or id, relations are asked for
the id through `Identify`), then the relation checks with `also` (404 when
denied, 503 when the backend cannot decide). The rules are validated strictly at
start and all problems are listed: unknown keys, object types and relations the
model does not have, path parameters the path lacks, a security that does not
match `public`, `session` on a public operation. Paths accept the id or the slug
of a record (the username for users and service accounts): a value with the
shape of an ULID is an id first and a slug when no record has it, anything else
is a slug; a type without a slug is reachable by id only. The shared resolver
(`authorize_resolve.go`) does this for every type through a lookup and hands the
record id to the relation checks; `resources.go` holds only the table of this
repository. A user route (`/users/{user_id}`) only addresses people; a service
account id there answers 404, service accounts are reached through
`/service-accounts`. Identifiers of every table are 26 character ULIDs. The
router returns an error when the contract cannot be loaded and the start command
exits through `common.Fail`.

- Each OpenAPI operation carries an `x-authz` rule, and the route table is the
  contract: `pkg/router` registers every operation from the generated interface
  and `pkg/api/v1/authorize.go` enforces the rule around it, a test fails for an
  operation without one. The vocabulary:

  ```yaml
  x-authz: {relation: admin, object: "group:{group_id}"}  # path parameter
  x-authz: {relation: admin, object: "platform:gopad"}    # platform admins
  x-authz: {relation: .., object: "..", also: [{relation: .., object: ".."}]}  # all must hold
  x-authz: {authenticated: true}                          # any signed in user
  x-authz: {authenticated: true, list: group}             # a list the handler scopes
  x-authz: {public: true}                                 # anyone (with `security: []`)
  x-authz: {authenticated: true, session: true}           # credentials: sessions only
  ```

  The subject is `user:<id>`. The records of the path (`group_id`, `user_id`)
  are loaded into the request context by the same middleware. A denied resource
  answers `404`, a denied platform operation `403`. A check the backend cannot
  decide (unreachable, failing) answers `503` for every kind of rule, `also`
  included, is logged and counted in
  `<namespace>_authz_check_errors_total{relation}`, and is never allowed.
  `session: true` marks an operation that hands out or manages credentials
  (token management, refresh): a request authenticated by an access token is
  refused with `403`. The `platform` type is answered by the platform admin flag
  of the user, not by a tuple. `gopad-api routes` prints the table
  (`--format table|json`).

- List endpoints use `ListObjects` or filter a candidate set with `BatchCheck`;
  never fetch everything and filter in the client.
- Authorization decisions use consistency settings appropriate to the call:
  `MINIMIZE_LATENCY` for reads, `HIGHER_CONSISTENCY` right after a share change.

### 6.3 Writing tuples

Tuple writes are a side effect of domain changes (create document, add member,
share). They are written **in the same logical step** through a transactional
outbox: the domain change and an outbox row commit together, a worker applies
the tuple write to OpenFGA with retries. This keeps database and OpenFGA
eventually consistent and tolerates OpenFGA downtime. Where a user must see the
effect immediately (sharing a document with yourself as owner), the handler
performs a synchronous write and falls back to the outbox on failure.

### 6.4 Rebuild

A `gopad-api authz rebuild` command recomputes all tuples from the database and
reconciles them with OpenFGA. It is idempotent and safe to run while serving.
This is also the migration path when the authorization model changes shape.

---

## 7. Job queue and realtime

### 7.1 Queue

A background job system carries work that must not run in a request handler:

- cleanup of expired data and orphaned uploads;
- authorization tuple writes (outbox relay);
- mail and notification delivery;
- exports (PDF, HTML, ZIP), thumbnails, search indexing;
- scheduled jobs (cron-like), with a single-fire guarantee across replicas.

Interface: enqueue with a name, payload, optional delay, unique key and retry
policy; consume with at-least-once delivery, a lease, bounded retries with
backoff and a dead state.

**Durability and delivery.** Work is carried by a durable queue (NATS JetStream
work-queue streams), not by polling database rows. Three layers:

| Layer                      | Holds                                                                                                        | Technology                                               |
| -------------------------- | ------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------- |
| **Queue** (durable)        | Jobs: name, small versioned payload, delay, unique key, delivery count, dead letters                         | JetStream streams with ack, redelivery and `max_deliver` |
| **Outbox** (database)      | Work that must commit atomically with a domain change, such as authorization tuple writes and deprovisioning | small table `outbox`, drained by a relay                 |
| **Broker** (plain pub/sub) | Wake-ups, cancellation requests, cache invalidation, presence and live fan-out, at-most-once                 | core NATS                                                |

- **Enqueue.** A handler publishes directly when no atomicity is needed.
  Otherwise it writes an `outbox` row in the same transaction as the domain
  change; a relay publishes it after commit with the outbox id as the
  de-duplication key (`Nats-Msg-Id`) and deletes the row once the queue has
  acknowledged it. Rows live for seconds, so the table stays tiny and jobs add
  no claim, heartbeat or retention churn to the database. This matters most on
  SQLite, where the single writer is shared with document persistence.
- **Consume.** Workers use pull consumers. The ack wait is the lease, a failure
  is retried with backoff until `max_deliver` (5) is reached, then the message
  goes to the dead letters. **Handlers must be idempotent.**
- **Dead letters.** The stream `JOBS_DLQ` (subjects `dlq.>`, kept for
  `queue.dlq_max_age`) holds what gave up: a job whose last delivery failed,
  whose handler returned `queue.Permanent(err)` (no retry helps), or whose
  worker died without a result (found through the JetStream `MAX_DELIVERIES`
  advisory of the `JOBS` stream, reason
  `exhausted its delivery attempts without a result`). The dead letter carries
  the original payload and the headers `Job-Queue`, `Job-Error` (shortened,
  credentials removed), `Job-Attempts`, `Job-Failed-At`, `Job-Reason`, `Job-Id`
  and `traceparent`; a message id per job keeps the worker and the advisory from
  reporting it twice. The broker lists them (`DeadLetters`, `CountDead`), puts
  one back on its queue as a new job (`RetryDead`, at least once, repeated
  retries of one dead letter are dropped) or removes it (`DiscardDead`).
  Platform admins reach this through `GET /admin/dead-letters`,
  `POST /admin/dead-letters/{sequence}/retry` and
  `DELETE /admin/dead-letters/{sequence}` and the "Dead letters" page of the
  interface (Retry, Cancel), nothing else touches the dead letters (no command,
  no direct access to the queue); the API pages through the stream by sequence
  (newest or oldest first, reading only the page) and sorts by another column
  over at most the 5000 oldest in memory; it never returns a payload, only
  queue, error, attempts, `failed_at`, `trace_id` and size. Metrics: gauge
  `<namespace>_job_dead_letters` (read at every scrape) and counter
  `<namespace>_job_dead_letters_total{queue}`.

  Runbook for the alert `<namespace>_job_dead_letters > 0` for 15 minutes:

  ```yaml
  - alert: GopadDeadLetters
    expr: gopad_api_job_dead_letters > 0
    for: 15m
    annotations:
      summary: Jobs of the queue gave up and wait for an operator
  ```

  Look at the list (page or `dlq list`), read `error` and follow `trace_id`, fix
  the cause, then retry what should run and discard what is obsolete. A dead
  letter that fails again lands in the dead letters again as a new entry.

- **Schedules** fire once across replicas: each tick creates the key
  `(schedule, fire_time)` in a JetStream KV bucket (or a unique outbox row) and
  only the winner enqueues the job. No leader election.
- **Reconcile.** Derived state can always be recomputed (`authz rebuild`,
  cleanup scans), so a lost job heals instead of corrupting data.

Drivers:

| `queue.driver`       | Where                                                                                              | Use                         |
| -------------------- | -------------------------------------------------------------------------------------------------- | --------------------------- |
| `embedded` (default) | JetStream inside the process, in-process connection, **no listener**, file store                   | single replica, development |
| `nats`               | external NATS cluster with JetStream (`queue.address`, credentials/token, TLS), replicated streams | multiple replicas, HA       |

There is no Redis queue driver: JetStream covers the embedded, the external and
the clustered setup, Redis is only used for rate limiting.

**State directory.** `queue.embedded.store` defaults to `file`: the embedded
server keeps its streams on the **local filesystem** at `queue.embedded.path`
(default `storage/queue`), never on object storage or an unlocked network share.
In the chart this is the same PersistentVolume as SQLite and local uploads, so
it costs no extra volume. `memory` is for tests and ephemeral setups: queued
jobs are lost on restart and the outbox and the reconcile jobs recover the state
that matters. The embedded queue is **refused with more than one replica**
because it only reaches its own process (`server.strict`). Redis and external
NATS need no directory on the application side.

Scheduled jobs are registered in code and fire through the unique key described
above.

### 7.2 Realtime collaboration

Live editing uses a **CRDT** (Yjs-compatible) document protocol over WebSocket:
the editor on the client holds the Yjs document, the server relays and persists
updates.

- Each document has an update log and periodic snapshots in the database; the
  Markdown text in the document row is a derived, searchable copy.
- With one replica, the hub is in process. With several, updates and presence
  are fanned out through the queue backend's pub/sub (NATS subjects pub/sub) so
  that clients on different replicas see each other.
- The WebSocket handshake performs the same authentication and a
  `can_edit`/`can_view` check as the REST API; permission changes close or
  downgrade active connections.
- Presence (cursors, names) is ephemeral and never persisted.

`[VERIFY]` choice between a Go implementation of the Yjs sync protocol and a
server that only stores opaque updates (§19).

---

## 8. Storage

### 8.1 Database

- ORM: bun. Drivers: SQLite (default, in-memory for tests), PostgreSQL, MySQL,
  MariaDB.
- Migrations are timestamped Go files in `pkg/migrations/`. With
  `database.migrate=true` (default) the server applies them at start **under a
  database lock**; with `false` it never writes the schema, it waits (about two
  minutes, logging the number pending) until `gopad-api database migrate` has
  applied them and fails naming that command when the time is over. The same
  switch covers the datastore of the embedded authorization engine, which
  `database migrate` prepares together with its store and model.
  `database.migrate=true` with `server.replicas > 1` is a configuration error.
  The Dex table is a migration of its own and the JetStream streams are not
  schema.
- Migrations must work on all supported drivers and are tested against each in
  CI. Schema changes follow expand/contract so that a rolling update with old
  and new replicas side by side works.
- IDs are ULIDs (strings).

### 8.2 Files

The upload driver stores attachments and exports:

| Driver | Backing                                                                                                                                                                                                          |
| ------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `file` | Local directory. Single replica, or a shared `ReadWriteMany` volume.                                                                                                                                             |
| `s3`   | Any S3-compatible object store: AWS S3, RustFS, and others. Path-style and virtual-host style addressing are configurable, custom endpoint, region, credentials from config, files, or the AWS credential chain. |

Rules: keys are generated (ULID plus a sanitised name), never taken from the
client; content type and size limits are enforced; downloads are served through
the API with an authorization check or through short-lived presigned URLs for
the `s3` driver; deletion goes through a job and tolerates repeats.

---

## 9. API conventions

- REST, JSON, base path `/api/v1`, described by `openapi/v1.yaml`.
- Server interfaces generated with `oapi-codegen`, TypeScript client with
  `@hey-api/openapi-ts`. Generated files are never edited.
- Errors use one shape (RFC 9457 problem details) with a stable machine-readable
  `code`, a localised `title`/`detail` (§11) and field-level validation errors.
- Pagination with cursors for unbounded collections; `limit` bounded
  server-side.
- Long operations return `202` and a job/operation resource that can be polled.
- Idempotency keys on unsafe creates where a client retry would duplicate data.
- Versioning: `v1` is additive only; breaking changes need `v2`. CI diffs the
  contract.
- Input validation lives in `pkg/validate` (ozzo-validation).

---

## 10. Frontend

- Vue 3 (Composition API, `<script setup>`), Vite, TypeScript, Pinia, Vue
  Router, TailwindCSS, Reka UI, TanStack Table, vee-validate + Zod.
- The compiled SPA is embedded with `go:embed` (`pkg/frontend`) and served by
  the binary, with SPA fallback routing and cache headers (hashed assets are
  immutable, `index.html` is never cached).
- The editor is a Markdown source editor (CodeMirror 6 with the Yjs binding,
  `[VERIFY]` in §19) with a live preview and a formatting toolbar; the preview
  sanitises output, since Markdown may contain raw HTML.
- All API access goes through the generated client in `frontend/client/`.
- Sign-in is handled by the backend (§5.3); the SPA never sees a password or an
  OIDC client secret.
- Accessibility: keyboard operable, labelled controls, sufficient contrast,
  light and dark theme.
- Every new piece of frontend code ships with a Vitest test (see AGENTS.md).

---

## 11. Internationalisation

### 11.1 Scope

Both ends are localised. **German (`de`) and English (`en`)** are required from
the first release. English is the source and fallback language.

### 11.2 Frontend

- `vue-i18n` with lazy-loaded locale bundles; ICU-style message format with
  plurals.
- Locale resolution order: explicit user choice (stored in the profile and
  `localStorage`), then the IdP `locale` claim, then `navigator.languages`, then
  `en`.
- Dates, numbers and relative times use `Intl`. No string concatenation for
  translated sentences.
- Missing-key checks run in CI; the default locale is complete or the build
  fails.

**Translating the web interface.** The catalogs are
`frontend/i18n/locales/<lang>.json`, nested vue-i18n messages. `en.json` is
written in the repository with the code; every other language is translated on
[Hosted Weblate][weblate], which commits its changes back. The component there
has the file mask `frontend/i18n/locales/*.json`, the monolingual base file
`frontend/i18n/locales/en.json`, the format "JSON nested structure file" and a
JSON output with sorted keys and an indentation of two spaces, so that its
commits pass the check unchanged. `task fe:i18n:check` (`mise run i18n:check`,
part of `task fe:lint` and so of `task check` and CI) verifies the format, that
no language has a key the source lacks, placeholders, linked messages and plural
forms, that every key code uses exists and every key is used, and that a
translated view has no text left in its template; the views that are not
converted yet are only counted (`--strict` lists them). A language named in
`I18N_REQUIRE` (default `de`) must be complete, any other language may be in
progress and falls back to English text by text. `task fe:i18n:fix` sorts and
formats the files and never changes a text. A new language also needs its entry
in `frontend/i18n/index.ts` today.

**Translating the server.** The texts of the server are gettext catalogs in
`locales/`: `messages.pot` is the template, `<lang>.po` a language, both
embedded in the binary (`pkg/i18n` loads them, negotiates the language and
translates with plural forms). `task be:i18n:extract` scans the code for the
calls of the translator (`T`, `TC`, `N`, `NC` with literal texts) and for the
fixed texts of the API answers (`Message: ToPtr("…")` of a `Notification` in
`pkg/api/v1`, context `api`), writes the template and merges it into every
catalog: a new message is empty, a reworded one keeps its translation marked
fuzzy, a removed one is dropped. The template is deterministic (sorted, file
references without line numbers, no dates), so a stale one is a diff. The tool
is the Go program `hack/i18n`; `task be:i18n:check` (`I18N_REQUIRE=<lang,…>`
names the languages that must be complete) verifies that the template matches
the code and that placeholders and plural forms of the translations are right.
It is part of `task be:lint`, and German has to be complete by default.
**(partial)** The handlers do not translate their answers yet: the catalogs and
the package exist, the request language is not applied.

**Hosted Weblate.** One project with two components. The server: file format
"gettext PO file", file mask `locales/*.po`, template for new translations
`locales/messages.pot`; the template is updated in the repository only
(`task be:i18n:extract`), never by the service. The web interface: as described
above. `.weblate` configures `wlc`, the command line client, for the project.

### 11.3 Backend

- Catalogs are gettext files, `locales/<lang>.po` with the template
  `locales/messages.pot`, embedded with `go:embed` and loaded at start.
- The request locale is resolved by middleware: user preference, then
  `Accept-Language`, then the server default (`i18n.default`, `en`).
- Everything the server renders for humans is localised: API error `title` and
  `detail`, validation messages, mail templates, exports, server-rendered pages.
  Machine-readable `code`s are never translated.
- The user's preferred locale is a field on the user and is part of the job
  payload for asynchronous mails, because the job does not run in the request.

### 11.4 Source of truth

The database holds neutral data (codes, parameters); text is rendered at read
time in the reader's locale. Missing translations fall back to English, never to
the key. A CI check enforces key parity, sorted keys and matching placeholders
across languages. Translation management with an external service is optional
and never required to build. Adding a language means adding catalog files, no
code change.

---

## 12. Rate limiting

Rate limiting is **optional** and **off by default**.

- Enabled by `ratelimit.enabled`. Implemented as middleware before
  authentication for anonymous routes and after it for authenticated routes.
- Algorithm: token bucket per key. Keys: access token id, user id, else client
  IP. Limits are configured per route class with a rate and burst: `auth` (token
  verification failures; strictest, per IP), `read`, `write`, `upload`, `scim`,
  `websocket` (connects). Health probes and metrics are never limited.
- The client IP is derived from proxy headers only for the addresses in
  `server.trusted_proxies`.
- Drivers (`ratelimit.driver`, with `ratelimit.address` for Redis): `memory`
  (default, per process, correct for one replica) and `redis` (shared across
  replicas, atomic script).
- Responses: `429` with `Retry-After`, plus `RateLimit-*` headers (IETF draft),
  and a metrics counter per route class.
- An unreachable Redis follows `ratelimit.fail` (default `open`), logs a warning
  and increments a metric (`gopad_ratelimit_rejected_total{class}` counts
  rejections).
- Operators who already limit at an ingress or gateway should leave it off.

---

## 13. Observability

- **Logs:** structured `log/slog`, JSON in production, pretty in development;
  request id and subject id on every line; no tokens or document content in
  logs.
- **Metrics:** Prometheus on a separate listener (`metrics.addr`, optional
  token): HTTP, queue depth and age, job outcomes, OpenFGA check latency,
  database pool, websocket sessions, rate limit rejections.
- **Health:** `/healthz` (process alive) and `/readyz` (database, queue,
  authorization and, if embedded, Dex reachable). The readiness endpoint reports
  each dependency but always answers 200, so a short outage of one of them does
  not take every pod out of the Service.
- **Tracing:** OpenTelemetry (OTLP) optional (`tracing.*`), spans for requests,
  database queries (placeholders only, never values), authorization calls (no
  ids) and background jobs.
- **Audit log:** security-relevant events (sign-in, share changes, deletions,
  admin actions) are recorded in an append-only table.

---

## 14. Configuration

Layers, lowest to highest precedence: defaults, config file (`config/config.yml`
or `.json`), environment variable `GOPAD_API_<SECTION>_<KEY>`, flag. Viper and
Cobra. Secret values accept `file://` and `base64://` prefixes, are never logged
and never returned by the API. A JSON Schema is generated from the config types
(`hack/jsonschema`) into `config/config.schema.json` and
`config/auth.schema.json` (`mise run schema`); example files live in `config/`,
and a test fails when a flag is missing in the example or in the Helm values.
The configuration is validated at start and the process fails fast with one
message per problem, naming the offending key (missing secrets, the replica
rules of §4.2, Redis rate limiting without Redis, `auth.mode=external` without a
provider).

**Delivery and live reload** _(exists)_. The Helm chart renders `values.config`,
which has the keys of the configuration file, into a ConfigMap and mounts it as
a **directory** (no `subPath`), so that the kubelet updates the file in place
without a new image; the binary is started with `--config-file`. **No
configuration value travels as an environment variable** (the one exception is
the migrate hook of §15.2, which runs before the ConfigMap exists). Secrets are
not part of the file either: each is a Kubernetes Secret mounted read-only under
`/etc/secrets/<name>/`, and the file holds the setting as
`file:///etc/secrets/<name>/<key>`. `pkg/config` resolves `file://` and
`base64://` of every secret setting (`SecretKeys`) in one place after loading.

The process watches its file: `config.Watcher` builds on viper's
`WatchConfig`/`OnConfigChange` (which follows the symlink swap of a mounted
ConfigMap), debounces events (1s) and polls every minute as a safety net, which
also notices rotated secret files and a file viper cannot parse. A reload reads
defaults, file, environment and flags again, resolves secrets, validates, and
then either **applies** the new configuration (atomic snapshot,
`Watcher.Current`, subscribers told the changed keys), or **rejects** it and
keeps the running one: an unreadable or invalid file, or a change of any key
that needs a restart. Only key names are logged. The counter
`gopad_api_config_reloads_total{result=applied|rejected|unchanged}` counts the
outcomes.

Every key is classified exactly once (`HotKeys`, `RestartKeys` in
`pkg/config/keys.go`, enforced by a test); a key is `hot` only together with the
code that applies it:

| Class     | Keys                                                                                                                          | Applied by                                                 |
| --------- | ----------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------- |
| `hot`     | `log.level`, `log.pretty`, `log.color`                                                                                        | server command, live                                       |
| `hot`     | `ratelimit.<class>.rate` and `.burst` of `auth`, `read`, `write`, `upload`, `scim`, `websocket`, `i18n.default`               | _planned_: no consumer yet, it must read `Watcher.Current` |
| `restart` | everything else: listeners, connections, drivers, signing and encryption secrets, token lifetimes, a rotated `file://` secret | new process                                                |

The chart's `gopad-api.project.hot` helper lists exactly the `hot` keys (a test
compares it with `HotKeys`): a change of only those keys does not roll the pods,
every other change does (`checksum/restart` of the rendered file without the hot
keys, plus a checksum per chart-created Secret).

### Shared platform baseline

This service follows the same platform baseline as the other services of its
family: one configuration vocabulary, one set of embedded/external switches and
one set of base decisions. A key with the same name has the same meaning, the
same values and, unless a row says otherwise, the same default. Project specific
sections follow the baseline table.

**Sources and names.** Precedence from low to high: defaults, config file
(`config/config.yml` or `.json`), environment, flags (viper and cobra). The
environment variable of a key is `GOPAD_API_<SECTION>_<KEY>`, nested keys joined
with `_`. Secret values accept `file://` and `base64://`, are never logged and
never returned by the API. The configuration is validated at start; an invalid
combination names the offending key and stops the process.

| Section     | Keys (default)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| ----------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `server`    | `addr`, `host` (public URL, also the base of the Dex issuer), `root`, `cert`, `key`, `templates`, `frontend` (override of the embedded UI), `docs`, `trusted_proxies`, `replicas` (`1`, a hint set by the chart), `strict` (`true`: refuse unsafe combinations; `false`: log loudly)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `metrics`   | `addr`, `token`, `pprof`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `tracing`   | `endpoint`, `sample_ratio`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `log`       | `level` (`info`), `pretty`, `color`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `database`  | `driver` (`sqlite3`; `postgres`, `mysql`, `mariadb`), `address`, `port`, `username`, `password`, `name`, `options`, `migrate`; MariaDB reads and writes times in `loc=UTC` unless `options` sets `loc`, rows written under another location are not converted                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `auth`      | `mode` (`embedded`: Dex in process; `external`: the providers), `providers` (list of external OpenID Connect providers, all active at once, each with a `driver`: `oidc` or `entraid`, `name`, `client_id`, `client_secret`, `endpoints`, `mappings`, `admins`), `config` (optional file with the root keys `providers` and `connectors`, a path, `file:///path` or `base64://content`), `provision` (`allow`; `require-preprovisioned`), `link_by` (ordered list of `sub`, `email`, `username`, `upn`; default `sub,email`, with `auth.mode=embedded` `email`), `token.max_lifetime` (longest lifetime of an access token and the default, `8760h`), `dex.*` (`connectors` (Dex entries `type`, `id`, `name`, `config`), `static_users`, `local_users` (`true`), `development`, `expiry.id_tokens` (`24h`), `expiry.refresh_idle` (`168h`), `expiry.refresh_absolute` (`720h`); the session lifetime of the embedded Dex, ignored with `auth.mode=external`, restart) |
| `authz`     | `mode` (`embedded`; `external`); embedded datastore `driver`, `address`, `port`, `username`, `password`, `name`, `options` (empty: the main database, SQLite gets its own file); external `api`, `store`, `token`, `tls.*`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `queue`     | `driver` (`embedded`; `nats`), `address`, `username`, `password`, `token`, `tls.*`; embedded only: `embedded.path` (`storage/queue`), `embedded.store` (`file`; `file`, `memory`); `dlq_max_age` (`720h`, how long a dead letter is kept)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `upload`    | `driver` (`file`; `s3`), `path` (`storage/uploads`), `perms`, `endpoint`, `bucket`, `region`, `access`, `secret`, `pathstyle`, `proxy`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `ratelimit` | `enabled` (`false`), `driver` (`memory`; `redis`), `address`, `username`, `password`, `fail` (`open`; `closed`), per class `<class>.rate` and `<class>.burst`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `scim`      | `enabled` (`false`), `token`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `encrypt`   | `passphrase` (secrets at rest)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `admin`     | `subjects`, `emails`, `groups` (who is platform admin); bootstrap admin: `create` (`true`), `username` (`admin`), `email`, `password` (secret; empty: random, shown once on stdout), `password_policy` (`initial`; `initial`, `enforce`); `demo`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `i18n`      | `default` (`en`), `locales` (`en`, `de`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |

**Auth providers.** Providers and Dex connectors are configured inline in the
main file (`auth.providers`, `auth.dex.connectors`) or in an optional external
file whose location is `auth.config` (a plain path, `file:///path` or
`base64://content`; YAML or JSON with the root keys `providers:` and/or
`connectors:`, example in `config/auth.yml` and `config/auth.json`). The entries
of the file are appended to the inline ones after loading; names (providers) and
ids (connectors) must be unique across both, a duplicate is a validation error.
`client_id`, `client_secret` and every string in the `config` of a connector
accept `file://` and `base64://` and are resolved after the merge; an
unresolvable reference is an error that names the key, never the value. With
`auth.mode=embedded` upstream logins are Dex connectors (zero are allowed, local
users still work); with `external` at least one provider must exist after the
merge. All three keys need a restart.

**Project sections:** none beyond the baseline yet; collaboration settings are
added here when they exist.

**Rate limit classes** (shared names): `auth`, `read`, `write`, `upload`,
`scim`, `websocket`. Health, metrics and machine-to-machine transports are never
limited.

**Embedded and external.** Embedded components are the default, external
settings take precedence, and every embedded component sits behind an interface
with the same contract test as its external alternative.

| Concern        | Embedded default                                               | External alternatives                                                           |
| -------------- | -------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| Authentication | Dex as a Go library under `/dex`                               | any OIDC issuer (Keycloak, authentik, Kanidm, an external Dex), native Entra ID |
| Authorization  | OpenFGA as a Go library, datastore on the main database        | external OpenFGA                                                                |
| Queue          | NATS inside the process, state on the filesystem if persistent | external NATS                                                                   |
| Database       | SQLite                                                         | PostgreSQL, MySQL, MariaDB                                                      |
| Files          | local filesystem                                               | S3 API (AWS S3, RustFS, MinIO-compatible)                                       |
| Rate limiter   | memory                                                         | Redis                                                                           |

**Topologies.** Two Helm profiles: `standalone` (one replica, everything
embedded, one volume for `storage/`) and `ha` (several replicas, external
database, queue and object storage, authentication and authorization either
external or embedded on the shared database). With `replicas > 1` the server
refuses to start (`server.strict`) on SQLite (application, OpenFGA or Dex
storage) and on the embedded queue.

**Access tokens.** `gpt_<kind>_<random>`, kinds `user`, `scim`, `service`; only
a SHA-256 hash and a display prefix are stored, shown once, scoped, expiring,
revocable. Effective rights are the intersection of the token scopes and the
permissions of the owner. A token cannot create tokens.

**Users and Dex.** Two kinds of user exist, and the line between them is who
holds the credential.

- **Local users** (`auth.dex.local_users`, default `true` with
  `auth.mode=embedded`) use Dex's built-in password connector
  (`enablePasswordDB`). Dex stores the bcrypt hash, renders the login form,
  verifies the password and issues the tokens, so it owns the **credential and
  the authentication**. Gopad never stores a password; it compares one only in
  the self-service change below and leaves all other verification to Dex. It
  manages these entries through Dex's own API implementation **in process** over
  Dex's storage (no gRPC listener): create, update the hash, delete, list. The
  Dex `userID` is the Gopad user id, which keeps the password entry and the user
  record one to one. A password is bcrypt-hashed in the request that carries it
  and is never persisted or logged by Gopad.
- **Connector users** (LDAP, GitHub, OIDC, SAML, …) keep their identity
  upstream. They exist in Gopad only as claims at login or as a SCIM record
  before the first login.

Gopad owns the user **record**: profile, locale, `active`, groups, OpenFGA
tuples and access tokens. The record is created by the first login
(`auth.provision: allow`), by SCIM, or together with a local user, and is
matched by `auth.link_by`. Dex's `sub` is opaque (it encodes connector and
upstream id), so a SCIM `externalId` cannot match it: with embedded Dex the rule
is a verified `email` or the `username`, while a local user links exactly
because Gopad chose the `userID`. With an external issuer `sub` is preferred.

Lifecycle of a local user: an admin creates it with the API, the UI or
`gopad-api user create`; deactivation sets `active=false`, which Gopad enforces
immediately, removes the Dex password entry and revokes the user's refresh
tokens and offline sessions. Dex has no sign-up, no password reset by e-mail and
no disabled flag, so admins reset passwords. **Self-service password change:** a
signed-in local user supplies the old and the new password in the UI; Gopad
compares the old one with the hash of the Dex entry in process, writes the new
bcrypt hash and revokes the user's other sessions. The password exists in Gopad
only for that request and is never stored or logged. `auth.dex.static_users`
remains as a read-only, config-seeded list for development. Production installs
with an upstream directory use a connector instead. `[VERIFY]` the in-process
API of the pinned Dex version and the exact `sub` encoding of the `local`
connector.

**Bootstrap admin.** With `auth.mode=embedded` and `auth.dex.local_users`,
`admin.create` (default `true`) makes sure one local platform admin exists at
every start, from `admin.username`, `admin.email` and `admin.password` (a
secret; `file://` and `base64://` work). Its **identity** (username, e-mail,
`active`, the `platform#admin` tuple) is reconciled on every start, so the flags
stay the source of truth for who the bootstrap admin is. Its **password**
follows `admin.password_policy`:

| `admin.password_policy` | Behaviour                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ----------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `initial` (default)     | The password is set only when the Dex entry is created. Later starts never touch the hash, so the admin can change it in the UI. A new admin always gets a password: `admin.password`, or when that is empty a generated one (`pkg/secret`, 24 alphanumeric characters) that is written once to stdout of the process as a marked block, never to the log (`gopad-api token create` writes it to stderr, stdout stays the token). There is **no built-in default password**. |
| `enforce`               | A set `admin.password` is applied on every start (declarative, for GitOps); a change made in the UI is reverted at the next start. An empty `admin.password` changes nothing of an existing admin (nothing to enforce, never regenerated).                                                                                                                                                                                                                                   |

Dex keys password entries by e-mail, so a changed `admin.email` renames the
entry and carries the existing hash over. With `auth.mode=external` or
`auth.dex.local_users=false` the keys `admin.create`, `admin.username`,
`admin.email`, `admin.password` and `admin.password_policy` are ignored with a
log line, and only `admin.subjects`, `admin.emails` and `admin.groups` apply.

**User command.** `gopad-api user` manages local users directly against the
database and Dex storage with the same configuration as the server. It needs
neither a running server nor an API token, so it also serves as the recovery
path after a lockout:

| Command                                              | Effect                                                                                                                                       |
| ---------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `user list`                                          | List users (`--output table                                                                                                                  | json`, `--active`, `--admin`) |
| `user show <id\|username\|email>`                    | Show one user                                                                                                                                |
| `user create`                                        | `--username`, `--email`, `--name`, `--locale`, `--admin`, and the password through `--password-file`, stdin or an interactive prompt         |
| `user update <ref>`                                  | Change profile fields, e-mail or locale                                                                                                      |
| `user delete <ref>`                                  | Delete the record, the Dex entry, the tuples and the tokens                                                                                  |
| `user activate <ref>` / `user deactivate <ref>`      | Toggle `active`; deactivation also revokes sessions                                                                                          |
| `user password <ref>`                                | Set a new password (prompt, `--password-file` or stdin; a password on the command line is refused unless `--insecure-cli-password` is given) |
| `user admin grant <ref>` / `user admin revoke <ref>` | Add or remove the platform-admin tuple                                                                                                       |

The command goes through the same service layer as the API (record, Dex entry
and tuples in one step), so the two cannot drift. It only manages local users;
connector users are managed upstream or by SCIM, and for them only `list`,
`show` and `deactivate` are allowed. Changes are visible to a running server
because the state is in the database, and cached entries are invalidated through
the queue broker where available. `[VERIFY]` SQLite locking when the server is
running (WAL and busy timeout).

**Locales.** The server keeps gettext catalogs in `locales/` (`messages.pot`,
`<lang>.po`), the web interface nested JSON files in `frontend/i18n/locales/`
(`en.json`, `de.json`); English is the source and the fallback. Checks verify
that the template matches the code, key parity and placeholders.

**Local development.** mise daemons (pitchfork) with the shared names:
`postgres`, `mariadb`, `rustfs` plus `bucket`, `nats`, `redis`, `openfga`,
`dex`, `keycloak`, `mailpit`. The default loop needs none of them.

**Base decisions** (shared; change them in every service or in none):

| #   | Decision                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| P1  | No own authentication: no passwords, login forms, MFA or credential sessions. Dex is embedded by default and replaceable by any OIDC provider.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| P2  | `pkg/authn` is kept as a thin OIDC relying party with a native `entraid` driver; Google, GitHub, Gitea and GitLab come from Dex connectors.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P3  | Dex and OpenFGA are embedded as Go libraries in the same process, never as child processes.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P4  | Dex owns credentials and authentication: local users live in its built-in password connector (`enablePasswordDB`), connector users upstream. The application owns the user record (profile, state, groups, tuples, tokens), manages Dex's password entries through Dex's API in process, and never stores a credential.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| P5  | SCIM pre-provisions users and groups, linked at first sign-in by `auth.link_by`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| P6  | OpenFGA is derived state with a rebuild command; handlers write tuples through one service.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P7  | OpenFGA on MariaDB works through patches of upstream's MySQL migrations, applied in memory at start (`pkg/authz/migrations.go`), only for the embedded server and without a fork, dropped when upstream fixes it; fallback is an embedded datastore on SQLite or PostgreSQL.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| P8  | Work is carried by a **durable queue**, not by polling database rows. The queue is NATS JetStream (work-queue streams with ack, redelivery and dead letters) behind one `queue` interface: `embedded` (JetStream in process, no listener, file store at `queue.embedded.path`, default `storage/queue`, on the same volume as SQLite and local uploads), or `nats` (external cluster, replicated streams). A change that must commit atomically with a domain change (tuple writes, deprovisioning) writes a small **outbox** row in the same transaction; a relay publishes it and deletes it. Wake-ups, cancellation, invalidation and live fan-out use the plain broker with at-most-once semantics. Handlers are idempotent, schedules fire once through a unique key, and a periodic reconcile re-derives state so a lost job heals. `queue.embedded.store` is `file` by default; `memory` is for tests and ephemeral setups. The embedded queue is refused with more than one replica. |
| P9  | Files go through `upload` with `file` and `s3`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| P10 | Rate limiting is optional and off by default.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| P11 | English and German in backend and frontend: gettext catalogs in `locales/` for the server, JSON files for the web interface.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| P12 | CLI and language SDKs live in their own repositories and are generated from the published OpenAPI document.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P13 | Local services run as mise daemons.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| P14 | The bootstrap admin is a **local Dex user** created from `admin.*` at start. Identity (username, e-mail, platform-admin tuple) is reconciled on every start; the password follows `admin.password_policy`: `initial` (default, set only when the entry is created, never overwritten) or `enforce` (applied on every start). There is no built-in default password. Local users are managed offline with the `user` subcommand of the server binary.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |

Minimal run (everything embedded):

```bash
GOPAD_API_SERVER_HOST=http://localhost:8080 \
GOPAD_API_ENCRYPT_PASSPHRASE=<32 random chars> \
gopad-api server
```

---

## 15. Deployment

### 15.1 Artifacts

- Static binaries (`CGO_ENABLED=0`), packages (DEB, RPM), a container image
  (GHCR, Docker Hub, Quay), a Homebrew formula, and the Helm chart.
- Signed artifacts (cosign) and SBOMs.

### 15.2 Helm chart (`chart/`)

The chart is a supported deliverable, versioned together with the application.

- **Profiles** selected by values:
  - `standalone` (default): one replica, SQLite, local uploads and the embedded
    queue state on one PersistentVolume, embedded OpenFGA, Dex and queue, local
    file storage on the same volume;
  - `ha`: `replicaCount > 1`, external PostgreSQL/MariaDB/MySQL, external NATS
    or Redis, S3 storage, external OIDC or Dex on the shared database, optional
    OpenFGA as its own Deployment, PodDisruptionBudget and anti-affinity.
- Values map one to one to the configuration of §14 (`database.*`, `auth.mode`,
  `authz.mode`, `queue.driver`, `upload.driver`, `ratelimit.*`, `scim.*`,
  `replicas`, `persistence.*`; one PVC in standalone, none in HA). Secrets are
  generated, referenced from an existing `Secret` (`existingSecret`) or managed
  externally, never defaulted to a constant. The `values.schema.json` is
  generated from the commented `values.yaml` by `hack/chart/schema.py`
  (`mise run schema`), so Helm refuses unknown keys and wrong types, and
  `chart/README.md` is generated by helm-docs from `chart/README.md.gotmpl` and
  the same comments (`mise run chart:docs`, checked by `schema:check`), and the
  config is delivered as a mounted ConfigMap directory with secrets as mounted
  files, no environment variables (§14). The chart has no cleanup CronJob:
  cleanup runs inside the server on a fixed interval and moves to a scheduled
  queue job. With an external database a `database migrate` **hook job**
  (`pre-install`, `pre-upgrade`) runs before the pods; it is configured by
  environment variables from `config.database` because the ConfigMap and Secrets
  of the release do not exist yet, its password comes from an existing Secret or
  from the database Secret rendered as a hook resource of lower weight. The
  server retries the migration while another replica or the hook holds the lock.
  With the hook the chart renders `database.migrate: false` into the server
  configuration (a computed key), so the server waits for the job instead of
  migrating; without it (SQLite on one volume, `migrate.enabled=false` with one
  replica, or an embedded authorization datastore on SQLite, which lives in the
  pod and which the job cannot prepare) the built-in migrations stay on. More
  than one replica without the hook job is refused at render time. The job also
  prepares the embedded authorization datastore. Pods run non-root with a
  read-only root filesystem, a writable `storage/` volume, dropped capabilities
  and the runtime-default seccomp profile.
- **Configuration, secrets and rollout.**
  - The chart refuses combinations the server would refuse: `helm template`
    fails with one message per problem. `values.config` holds the keys of
    `config/config.yml` and nothing else (a test fails for a key that is not a
    configuration key); every pod gets `--config-file /etc/gopad/server.yaml`,
    and `auth.yaml` is added when `authFile` is set. The chart computes
    `server.addr`, `server.replicas`, `metrics.addr`, `log.pretty`, `log.color`
    and `auth.config` itself.
  - Secrets live under `secrets.<name>`: a value (the chart makes a Secret of
    it, an empty one is generated and kept on upgrades) or `existingSecret` with
    the key names. Every Secret is mounted read-only below
    `/etc/secrets/<name>/` and the file refers to its keys with
    `file:///etc/secrets/<name>/<key>` (`base64://` works for all secret
    settings too); a key name set to an empty string is not referenced.
    Credentials of `config.auth.providers` and `authFile.providers` use the same
    references through `secrets.providers.existingSecret`.
    `config.auth.providers` and `config.auth.dex.connectors` are inline,
    `authFile` (keys `providers` and `connectors`) becomes `auth.yaml`, its
    entries are appended and names must be unique across both.
  - The hook Secret `<release>-migrate` exists when the chart makes the Secrets:
    it is a hook resource itself (weight below the job, created right before
    it), the passwords are stored twice and it stays until the next install or
    upgrade replaces it, because Helm does not delete a hook that is not listed.
    Keep the Secrets yourself to avoid both. `mise run chart:valid` fails when a
    hook references an object that is a regular part of the release.
  - The process watches the mounted file, validates a change, applies hot keys
    and drops a file that is invalid or changes a restart key (logged with the
    key names, counted in `gopad_api_config_reloads_total`). A rotated Secret
    rolls the pods when its value comes from `values.secrets` or its Secret is a
    different one (both are part of the checksum); generated values never change
    once the Secret exists, and a rotated existing Secret is not seen by the
    chart. Restart keys are read once.
- Included: Ingress or Gateway API route, ServiceMonitor, NetworkPolicy,
  HorizontalPodAutoscaler (HA profile only), optional sub-charts or documented
  references for NATS, Redis, and PostgreSQL. Dex under `/dex` is exposed by the
  same Ingress.
- Rolling updates run migrations once (the hook job, or the built-in migration
  of a single node), pods become ready only after migrations complete.
- Chart tests: `helm lint`, `kubeconform`, and a values-versus-flags parity
  test, run for every profile in `chart/ci/*-values.yaml` (`standalone`, `ha`
  with Secrets the user keeps and `ha-created` where the chart makes them),
  including a proof that bad values (a typo, a wrong type, an unknown profile or
  enum) are refused by `values.schema.json` (`mise run chart:lint chart:valid`);
  an install test against `kind` runs in CI for both profiles.
- The standalone profile refuses `replicaCount > 1` through a chart-level `fail`
  guard (§4.2).

### 15.3 Other

A Docker Compose set under `hack/compose/` remains for evaluation. Packages ship
a systemd unit with hardening options.

---

## 16. Local development

Tooling is pinned with **mise** (`mise.toml`); builds are driven by **go-task**.
Dependencies of the application are started as **mise daemons** (`[daemons.*]`
with the `pitchfork` supervisor), so that one command brings up a realistic
environment without Docker Compose.

| Daemon     | Purpose                                                         | Notes                                               |
| ---------- | --------------------------------------------------------------- | --------------------------------------------------- |
| `postgres` | Shared database, scaled mode tests                              | Port 5432. Optional, SQLite is the default.         |
| `mariadb`  | MariaDB compatibility (database, embedded OpenFGA, Dex storage) | Port 3306.                                          |
| `keycloak` | External OIDC provider, realm imported from `hack/keycloak`     | Port 8180. Planned, not defined in `mise.toml` yet. |
| `openfga`  | External authorization mode                                     | Ports 8081 / 8082.                                  |
| `nats`     | External queue, JetStream enabled                               | Port 14220.                                         |
| `redis`    | External queue and shared rate limiting                         | Port 6379.                                          |
| `rustfs`   | S3-compatible object storage                                    | Ports 9100 / 9101.                                  |
| `bucket`   | Creates the bucket once `rustfs` is ready                       | Task daemon, `depends = ["rustfs"]`.                |
| `mailpit`  | Catches mail, once notifications exist                          | Ports 8025 / 1025.                                  |

Typical use:

```bash
mise install
mise daemons start --all           # or just the ones a scenario needs
task watch:server                  # hot reload, embedded defaults
task watch:frontend                # Vite dev server on :5173
```

Rules:

- Ports, credentials and data directories of daemons are defined in `mise.toml`,
  data lives under `storage/` (not committed), and development secrets are
  obviously fake.
- `hack/embedded.env` (the default) and `hack/daemons.env` export the matching
  `GOPAD_API_*` variables; `mise.toml` loads `hack/daemons.env` instead of
  `hack/embedded.env` when `GOPAD_API_DAEMONS` is set, which switches the
  application between embedded and external modes
  (`GOPAD_API_QUEUE_DRIVER=nats`, `GOPAD_API_UPLOAD_DRIVER=s3`, …). The default
  loop therefore needs no daemon, and in CI the same services come from CI
  service containers.
- Checks and generators are mise file tasks under `mise-tasks/`:
  `mise run schema` (config and values schema), `schema:check` (a generated
  schema is stale or an example does not validate), `chart:lint` (helm lint and
  render for every `chart/ci/*-values.yaml`), `chart:valid` (kubeconform, the
  hook check `hack/chart/hooks.py` and the values that must be refused),
  `bucket:create`. The Taskfile only wraps them (`task schema`, `schema:check`,
  `chart:lint`, `chart:valid`), `task check` runs them.
- Every external mode in §4.1 has a documented, one-command way to be exercised
  locally.

---

## 17. Security model

- **Trust boundary:** the OIDC issuer. Tokens from any other issuer are
  rejected. Issuer, audience and algorithm allow-lists are explicit
  configuration.
- **Transport:** TLS terminates at the ingress or in the binary; HSTS, secure
  and `SameSite` cookies when cookies are used.
- **Browser:** strict CSP (no inline script), CSRF protection for cookie-based
  sessions, sanitised Markdown rendering, `Content-Disposition: attachment` and
  `nosniff` on user uploads, uploads served from a separate origin when
  possible.
- **Secrets:** at-rest encryption of stored secrets with the configured
  passphrase (`pkg/secret`); rotation procedure documented.
- **Authorization failure behaviour:** fail closed.
- **Least privilege:** the embedded components bind to loopback or in-process
  transport only; only the main listener is public.
- **Supply chain:** pinned dependencies, `govulncheck`, secret scanning, signed
  releases, patches to third-party code (§4.3) tracked and minimal.
- **Privacy:** document content is not logged, deletion removes content,
  attachments and tuples; export of a user's data is supported.
- Security issues are reported by e-mail before any public issue, see
  [AGENTS.md][agents].

---

## 18. Testing and quality

- **Backend:** `testify`, `mockgen` mocks in `mock.go`, in-memory SQLite for
  store tests. Driver contract suites run against every implementation (§4.5).
- **Integration:** matrix over database (SQLite, PostgreSQL, MariaDB, MySQL),
  queue (embedded, NATS) and storage (file, S3 via RustFS), with the external
  services started as CI service containers or, for agents, throwaway containers
  (`mise run test:container`, images in `hack/containers.env`; the mise daemons
  are the developer's).
- **Authorization:** OpenFGA model tests covering every relation in §6.1, plus
  handler tests asserting that each operation declares `x-authz`.
- **Authentication:** tests against the embedded Dex and a Keycloak realm
  import, including expired, wrong-audience and wrong-issuer tokens.
- **Frontend:** Vitest with `happy-dom`, tests co-located with source (see
  AGENTS.md); end-to-end browser tests for the critical paths (sign-in, create,
  share, concurrent edit).
- **i18n:** a test fails on missing keys in `de` or `en`, on unused keys, and on
  placeholders that differ between languages.
- **Quality gates:** `gofmt`, `go vet`, `revive`, `golangci-lint`, ESLint,
  Prettier, `vue-tsc`, `govulncheck`, OpenAPI breaking-change diff, Helm lint.

---

## 19. Decisions

Recorded decisions, each reversible until the first stable release.

| #   | Decision                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | Reason                                                                                                                                                                                                                                             |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| D1  | Gopad has **no own authentication**; Dex is embedded by default.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | Passwords and sessions are a liability; an IdP does it better and enables SSO.                                                                                                                                                                     |
| D2  | Authorization is OpenFGA, embedded by default.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | One model for people, groups and sharing; scales from process to cluster.                                                                                                                                                                          |
| D3  | **NATS JetStream is embedded** as the queue, in process, with a file store under `storage/queue` on the same volume as SQLite; a small outbox table gives atomicity with domain changes. There is no Redis queue driver.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | Simple mode needs a built-in durable queue; NATS is the Go-native one and keeps semantics identical to external NATS. Jobs stay out of the database so they do not compete with document writes on SQLite.                                         |
| D4  | OpenFGA MariaDB fix ships as **patches** against a pinned upstream, only for the embedded server.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  | MariaDB is a supported database; upstream migration fails.                                                                                                                                                                                         |
| D5  | Gopad issues **opaque, hashed, scoped access tokens** (§5.6) for scripts, CLI, SDKs and SCIM. They require a prior OIDC sign-in to create and can only narrow the owner's rights.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  | Machines and CI need non-interactive credentials; IdP client credentials alone are too heavy for small installs.                                                                                                                                   |
| D6  | Local login, session JWTs and the `redirect` token kind are removed. Existing users are linked to (`iss`, `sub`) on first OIDC sign-in by the `auth.link_by` rule (§5.5).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | Existing code predates this model.                                                                                                                                                                                                                 |
| D9  | `pkg/authn` is **kept and narrowed** to generic OIDC plus native Entra; Google, GitHub, Gitea and GitLab come from Dex connectors (§5.2).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | One verifier, no provider zoo next to Dex, native Entra where Dex adds nothing.                                                                                                                                                                    |
| D10 | SCIM stays and **pre-provisions** users and groups as pending users, linked at first sign-in (§5.5).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | Shares and group tuples must work before the first login.                                                                                                                                                                                          |
| D11 | OpenFGA and Dex are embedded **as Go libraries**, not as child processes.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | One process, one lifecycle, one set of logs and metrics.                                                                                                                                                                                           |
| D12 | The base decisions on identity, authorization, queue, files, rate limiting, i18n, configuration vocabulary and local development are the same across the product family; the same section names, driver names and defaults are used (§14).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         | Operators learn one shape.                                                                                                                                                                                                                         |
| D13 | In embedded mode Dex's built-in password connector (`enablePasswordDB`, `auth.dex.local_users`) holds the credentials and does the authentication for local users; Gopad keeps the user record and manages Dex's password entries in process. Pre-provisioned users link by verified e-mail or username because Dex's `sub` is opaque.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | Gopad never stores a credential, and a fresh install can still log in without an upstream directory.                                                                                                                                               |
| D7  | CRDT-based collaboration (Yjs-compatible).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         | Offline tolerance and convergence without operational transform complexity.                                                                                                                                                                        |
| D8  | German and English are mandatory; English is the source.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | Product requirement.                                                                                                                                                                                                                               |
| D14 | The chart delivers the configuration as a generated, directory-mounted ConfigMap, never as environment variables; secrets are mounted files referenced as `file://`; every key is `hot` or `restart`, and the process reloads the file with a viper-based watcher that applies `hot` changes and rejects the rest.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | Hot reload without a new image and without pods rolling for keys that need no restart; secrets stay out of the file and the pod spec.                                                                                                              |
| D15 | The migrate hook job is the only environment-configured pod of the chart, and the server retries a locked migration.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | The hook runs before the ConfigMap and Secrets of the release exist, and replicas starting together must not fail on the migration lock.                                                                                                           |
| D16 | Periodic background work (the cleanup of expired tokens) runs as jobs of `pkg/jobs` on the durable JetStream queue, one enqueue id per period; the commands have no tickers. Tracing (`pkg/tracing`, `tracing.endpoint`, `tracing.sample_ratio`) is part of the baseline.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | Several replicas must work a job once, and a job must survive a restart. Redis is no queue driver, it stays for rate limiting only. `/readyz` reports each dependency and always answers 200, `<namespace>_dependency_up` exposes them as metrics. |
| D17 | Routing and authorization derive from `openapi/v1.yaml`: every operation declares `x-authz`, the router is generated from the contract and `pkg/api/v1/authorize.go` is the one enforcement point (2026-12-28).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | The hand-written chi tree and its per-route middleware duplicated the contract.                                                                                                                                                                    |
| D18 | Jobs that exhaust their deliveries or fail permanently are kept in the `JOBS_DLQ` stream (`queue.dlq_max_age`), listed, retried and discarded by platform admins through the API and the interface (2026-12-28).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | A job that is terminated is lost; an operator must be able to see and replay it.                                                                                                                                                                   |
| D19 | Access tokens are `gpt_<pat\|sat>_<random><checksum>`, stored as SHA-256 hash, scoped `read` or `write`, expiring (`auth.token.max_lifetime`), and valid only while their owner is active; service accounts are users of `kind=service` managed by platform admins; tokens never manage tokens (2026-12-28).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | Machines and CI need non-interactive credentials that follow the owner's rights and that a leak cannot extend.                                                                                                                                     |
| D20 | The legacy session login is gone: `/auth/login`, `/auth/refresh`, `/auth/redirect`, `/auth/providers`, `/auth/{provider}/request` and `/callback`, `/auth/verify`, `/profile/token`, the per-provider OAuth2 drivers, the session JWT (`pkg/token` keeps only access tokens), password verification (`ByCreds`) and the keys `auth.session.secret`, `auth.session.expire`, `auth.dex.client.secret` and the provider keys `callback` and `verifier`. `pkg/authn` is a generic OIDC resource server: the credential is an access token or a token of the issuer; the only route under `/auth` is the public `GET /auth/config` (2026-12-28).                                                                                                                                                                                        | One credential model for Dex and external issuers, no second login stack to keep safe.                                                                                                                                                             |
| D21 | The SPA is the public client `web` (authorization code, PKCE). Embedded: issuer `{server.host}{server.root}/dex`, verified in process; external: the `oidc` and `entraid` providers are the issuers, the other drivers (`github`, `gitlab`, `gitea`, `google`) need `auth.mode=embedded`, where they are Dex connectors. A user is found by (issuer, sub), then by `auth.link_by`, else provisioned (`auth.provision`). Admin claims only grant, never revoke; an unverified e-mail neither links a user nor matches an admin rule (2026-12-28).                                                                                                                                                                                                                                                                                   | Standard flow for browsers, no secret in the SPA, no account takeover through an unverified address.                                                                                                                                               |
| D22 | `gopad-api token create` (also `list`, `revoke`) creates access tokens straight in the database for scripts that start headless, and prints only the token on stdout (2026-12-28).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | Terraform and Ansible need a credential before anyone has used the web interface.                                                                                                                                                                  |
| D23 | The lifetime of a browser session is the one of the embedded Dex: `auth.dex.expiry.id_tokens` (`24h`) is the validity of an id token, `auth.dex.expiry.refresh_idle` (`168h`, Dex `validIfNotUsedFor`) ends a session that is not used, `auth.dex.expiry.refresh_absolute` (`720h`, Dex `absoluteLifetime`) ends it at the latest, idle must not exceed absolute. With `auth.mode=external` the issuer decides and the keys are ignored. The SPA follows `expires_in` of the issuer and renews through the refresh token; an API answer 401 renews once and retries once, then the user signs in again (2026-12-28).                                                                                                                                                                                                               | One place for the session length, no second clock in Gopad.                                                                                                                                                                                        |
| D24 | The embedded Dex always stores in the main database through `pkg/authn/dex/store`, our own implementation of Dex's `storage.Storage` on bun (SQLite, PostgreSQL, MariaDB) on the table `dex_objects`, so no Dex SQL storage, no `mattn/go-sqlite3` and no CGO are involved. The keys `auth.dex.storage.*` and the `<db>.dex` file are gone. Dex's conformance suite must pass against it on all three databases; a Dex update that changes the `Storage` interface fails the build on purpose (2026-12-28).                                                                                                                                                                                                                                                                                                                        | No fork of Dex and a static binary for every database.                                                                                                                                                                                             |
| D25 | The look of the embedded Dex (name, logo, favicon, theme) is fixed by the project and not configurable: the keys `auth.dex.theme.*` are gone. The pages show the product name, the logo and favicon are embedded assets served from the Dex mount under `theme/` (2026-12-28).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | Branding is part of the product, not of an installation.                                                                                                                                                                                           |
| D26 | The bootstrap admin respects `admin.password_policy`: a new admin always gets a password, `admin.password` or a generated one (`pkg/secret.Generate(24)`) that is printed once to stdout (stderr for `token create`) and never logged, which deliberately relaxes "never print a password" for exactly this case; an existing admin changes only with `enforce` and a set `admin.password`. The chart always generates `admin.password` into a Secret; without it read the first start's output (`kubectl logs`) (2026-12-28).                                                                                                                                                                                                                                                                                                     | A fresh install is never without a way in, and no default password exists.                                                                                                                                                                         |
| D27 | Authorization has one strict order (authenticate, session, platform refusal, load records, relations by id) and one strict rule validation at start; user routes address people only; migrations create every table in its final shape (no ALTER for columns introduced on an unreleased branch); identifiers are ULIDs; dead letters redact credentials in the error text (2026-12-28).                                                                                                                                                                                                                                                                                                                                                                                                                                           | One behaviour in every deployment and a schema without history of its own.                                                                                                                                                                         |
| D28 | Workspaces and documents get a backend skeleton with the names of this specification: `/workspaces`, `/workspaces/{workspace_id}/documents`, both addressed by id or slug, with `slug`, `name` (workspace) and `slug`, `title`, `content` (document, slug unique per workspace). The creator of a workspace becomes its `owner` through a tuple written by the store, a document gets the tuple `parent` to its workspace and inherits the rest, and the tuples go with the record. Lists are scoped through the checker (`ListObjects`), a backend that cannot answer is 503. Planned and not built yet: the web interface for them (a CRUD table each), the endpoints that share a workspace with users and groups, the real-time editing of a document and the group tuples the group relation of the model needs (2026-12-28). | The shared authorization code needs a domain with relation scoped lists; the pads of the product live in documents.                                                                                                                                |
| D29 | The migrations at start are optional: `database.migrate` (default true, restart class). A single node keeps the built-in ones, a chart deployment migrates in the hook job (`database migrate`, which also prepares the embedded authorization datastore) and renders `false`, and with `server.replicas > 1` `true` is refused. With `false` the server waits for the job and never writes the schema (2026-12-28).                                                                                                                                                                                                                                                                                                                                                                                                               | A single node needs no job, a fleet must not race on the schema.                                                                                                                                                                                   |

---

## 20. Open questions

- **Browser session model:** `pkg/authn` as backend-for-frontend with an
  HTTP-only session cookie is the working assumption (§5.3); a pure SPA with
  PKCE is the alternative. Confirm before the first release.
- **Yjs on the server:** a Go implementation of the sync protocol (server can
  merge, snapshot and index text) or opaque update storage (simple, but the
  server cannot derive Markdown without a client). Prototype both.
- **Library embedding:** confirm that the library APIs of the pinned Dex and
  OpenFGA versions are usable and stable enough (internal packages, config
  structs, shutdown). The decision is library embedding (D11); if a component
  turns out to be impossible to embed, that is a `decision` issue, not a silent
  fallback to a subprocess.
- **Link rule defaults:** which `auth.link_by` default is safe for each preset.
- **Search:** database full-text search versus an optional external engine.
- **Comments and history:** scope and storage for the first release.
- **Multi-tenancy:** is a workspace the only tenant boundary, or does a
  top-level organisation exist.
- **OpenFGA on the same database:** shared schema versus a separate database
  when the application database is SQLite.

[agents]: AGENTS.md
[weblate]: https://hosted.weblate.org/

# Dimora architecture

Dimora is a Go modular monolith for shared and personal workspaces. It serves accounts, workspaces, Botany, Inventory, Chores, Vitals, contextual sensors, Admin and Cassetto through the standard-library HTTP router. Each domain owns its HTTP handlers, records and PostgreSQL queries. `cmd/server` loads configuration, opens and migrates PostgreSQL, wires optional clients, and shuts down gracefully on SIGINT or SIGTERM.

## Workspaces and authentication

| Request | Workspace |
| --- | --- |
| No credentials and no `X-Workspace` | Shared workspace |
| `X-Workspace: home` | Shared workspace. Any supplied token must still be valid. |
| Valid session cookie or bearer token | The session owner's Personal workspace |
| `X-Workspace: personal` | The session owner's Personal workspace. A valid token is required. |

The launcher at `#/portal` uses `GET /api/v1/auth/me` for identity and allowed apps. Selecting Shared preserves identity. Effective access combines direct grants with all group grants in both workspaces. Clearing a direct grant leaves inherited access intact. Administrators have all apps. Vitals and Cassetto always require personal sessions, including native media downloads. New accounts receive a snapshot of the new member preset.

Anonymous access starts at `login_only` with no trusted networks or guest apps. In Network & Guest Access, set separate Trusted LAN and Unknown Guest grants for Botany, Inventory and Chores. Unknown guests with no grants see only sign-in. Single addresses are stored as /32 rules. Edit priority to reorder rules. Sign in with a provisioned administrator before adding IPv4 rules at `#/admin`. Lower priorities match first and deny wins ties. Deny and unmatched `deny_all` block new sign-ins, so verify a matching Trusted LAN rule before enabling `deny_all`. Authenticated sessions keep their member permissions. Network and permission changes invalidate the process cache. The single-replica deployment also refreshes it every 30 seconds.

Set `TRUSTED_PROXY_CIDRS` to comma-separated ingress proxy prefixes. Local development trusts none. The cluster deployment trusts the pod prefix and relies on the ingress NetworkPolicy to limit peers. Invalid forwarding chains and addresses on the pod overlay cannot grant anonymous app access. Check the current connection under Network & Guest Access. Keep the Traefik route on the LAN perimeter. Dimora validates the API host and browser origin against `PUBLIC_ORIGIN`.

Administrators provision accounts at `#/admin`. Public registration is off by default. Login and registration set a host-only HttpOnly, SameSite=Strict cookie scoped to `/api/v1/`, with Secure on HTTPS. Cookie clients send `X-Workspace: personal` on authenticated requests. Existing bearer sessions remain valid until expiry. Browsers upgrading from local storage must sign in again. Registration transactionally creates a user, their Personal workspace and their first session. PostgreSQL stores bcrypt password hashes and digests of random 256-bit session tokens. `SESSION_SECRET` keys the digests with HMAC-SHA-256 when configured. Sessions expire after seven days and logout revokes the supplied token. The auth handler bounds the number of concurrent password operations. Personal mode supports HTTP on loopback for local development. The LAN deployment explicitly sets `PERSONAL_ALLOW_INSECURE_HTTP=true` for its trusted LAN, where passwords and bearer tokens travel unencrypted. HTTPS deployments use an HTTPS public origin and Traefik's trusted forwarded scheme.

Every domain query scopes resources to the workspace resolved by middleware. Clients select a mode and the server resolves the actual workspace ID. Composite foreign keys bind child records and inventory location references to their workspace. Requests using another workspace's record ID return 404. Lists return JSON arrays and accept `limit` (default 50, maximum 100) and `offset` (default 0). Outside the multipart upload route, body-bearing writes require `application/json`. API responses use `Cache-Control: no-store` and carry `X-HomeKeep-Build`.

| Method and path | Contract |
| --- | --- |
| `POST /api/v1/auth/register` | Pass `username` and `password`. Username is normalized to lowercase and accepts 3–32 ASCII letters, digits or underscores. Passwords are 12–72 bytes. Returns 403 unless explicitly enabled, then 201 with `expires_at` and `workspace`. |
| `POST /api/v1/auth/login` | Same credentials and response shape. Returns 200. |
| `GET /api/v1/auth/me` | Return tier, client IP, network label, allowed apps, authentication status, mode, workspace and user. |
| `PATCH /api/v1/auth/profile` | Set `display_name` (up to 80 characters). |
| `POST /api/v1/auth/password` | Verify `current_password`, set `new_password` and revoke other sessions. |
| `GET /api/v1/admin/settings` | Read policy, connection, rules, groups, sensor configuration and available locations. |
| `POST /api/v1/admin/groups` | Supply `name`, `description` and `user_ids`. PUT or DELETE the group by ID to replace membership or remove it. |
| `PUT /api/v1/admin/groups/{id}/permissions` | Replace group grants with `allowed_apps`. Use `/api/v1/admin/permissions/{id}` for direct user grants. |
| `GET /api/v1/admin/health` | Read build, service health, storage and recent audit summaries. Redis is present only when configured. |
| `GET /api/v1/admin/users` | Administrators can list profiles, roles, access state, active sessions and Cassetto usage. Each session includes a public UUID, client IP, user agent (up to 256 characters), timestamps and a current-session flag. Activity updates after two minutes or when the IP changes. |
| `DELETE /api/v1/admin/users/{id}/sessions/{sessionId}` | Revoke one active session by its public `session_id` and record the action in the audit log. Returns 204 or 404 if the session is absent, expired or belongs to another user. |
| `POST /api/v1/admin/users` | Create a user and Personal workspace with `username`, `password`, optional `display_name` and `is_admin`. |
| `PATCH /api/v1/admin/users/{id}` | Edit display name, role, `disabled` or reset another user's password. Set `revoke_sessions` to true to revoke all sessions. Disabling or resetting revokes all sessions. |
| `DELETE /api/v1/admin/users/{id}` | Delete the user, personal records and local originals and thumbnails. Encrypted remote copies remain. |
| `DELETE /api/v1/auth/session` | Revoke the session and clear its cookie. Returns 204. |
| `GET /api/v1/workspace` | Return the selected workspace ID and kind, with owner details in Personal mode. |

## PostgreSQL and optional Redis

PostgreSQL 16 is the sole durable store for accounts, sessions and domain records. The server uses a pool capped at eight connections and makes six boot attempts with a two-second delay between failures. Each connection probe is bounded by two seconds, and a successful probe starts a migration attempt. An advisory transaction lock serializes migrations across replicas. Embedded SQL files run in filename order and are recorded in `schema_migrations` in the same transaction as their DDL. Add a new numbered file for schema changes.

For the cluster, the dedicated `home_keep` login owns the `home_keep` database and uses `NOSUPERUSER NOCREATEDB NOCREATEROLE`. The existing daily `pg_dumpall --no-role-passwords` job covers the database and role. Restore role credentials from the deployment secret. The server starts listening after migrations commit. `/healthz` tests that it can serve HTTP and `/readyz` checks PostgreSQL.

Redis is opt-in through `REDIS_ADDR`. The `home-keep` ACL uses `~home-keep:*` and the client writes only short-lived room climate snapshots under `home-keep:env:latest`. For the commands used here, grant GET, SET and the connection commands needed by the ACL client. Use the cluster's RAM-only Redis configuration with RDB and AOF disabled. Eviction, a missing secret, or a Redis outage leaves the server serving requests through its in-process cache and pi-mix. PostgreSQL backs authentication, persistence and readiness.

## Botany

| Resource under `/api/v1/botany` | Fields and behavior |
| --- | --- |
| `/plants`, `/plants/{plant}` | Profiles contain `name` and optional `species`, `room` and `notes`. Deleting a plant deletes its schedules and observations. |
| `/plants/{plant}/schedules`, `/plants/{plant}/schedules/{schedule}` | Recurring care with `action`, `interval_days` (1–3650) and RFC 3339 `next_due_at`. |
| `POST /plants/{plant}/schedules/{schedule}/complete` | Records an observation for the schedule action and advances the due time by the schedule interval from completion, in 24-hour days. Both changes commit atomically. |
| `/plants/{plant}/observations`, `/plants/{plant}/observations/{observation}` | Keep care and condition logs with `kind`, optional `notes` and RFC 3339 `observed_at`. Creation defaults the timestamp to now. Updates preserve the timestamp when omitted. |
| `GET /environment`, `GET /climate/state` | Garden readings from enabled, visible sources linked to Botany. |


Resource collections support GET and POST. Individual resources support GET, PUT and DELETE. Creation returns 201, PUT returns 200, and deletion returns 204. POSTing to `/complete` records one completion per successful call.

## Sensor hub

Configure feeds under Sensors & Integrations. Unattached feeds remain available for administrator testing. Botany uses `GET /api/v1/botany/sensors`. Inventory uses `GET /api/v1/inventory/sensors` for the active workspace and `GET /api/v1/inventory/locations/{id}/sensors` for a location. Choose a shared location for cross-user access. Readings and history require the attached app grant and source visibility. Visibility admits administrators only, selected users and groups plus administrators, or Trusted LAN clients and authenticated members. Disabled feeds return no readings.

`GET /api/v1/sensors/sources/{id}/history?range=24h` also supports `7d` and `30d`. Points have numeric `ts` (Unix seconds) and `value`. The pi-mix adapters use the typed state fields and sensor metrics offered by the editor. State snapshots are cached for 20 seconds and history for 60 seconds.

For an HTTP JSON source, set `url`, a dotted numeric `field` such as `soil.moisture`, and optionally `timestamp_field` in Unix seconds. Without a timestamp the reading uses retrieval time. An optional `history_url` receives `start` and `end` Unix seconds and should return an array of points. Without that URL the source is live-only. HTTP requests reject redirects and pin a validated DNS address. Configure NetworkPolicy egress for sensor destinations. Avoid putting secrets in URLs. The configuration is visible to administrators.


## Inventory

| Resource under `/api/v1/inventory` | Fields and behavior |
| --- | --- |
| `/locations`, `/locations/{location}` | A location has `name`, `kind` and `parent_id`. A `room` has no parent. `shelf` and `cabinet` belong to a room. `container` and `bin` belong to a shelf or cabinet. Deleting a location with children or items returns 409. |
| `/items`, `/items/{item}` | An item belongs to any valid location and has `name`, optional `description`, nonnegative integer `quantity`, optional `low_stock_threshold` and up to 20 normalized tags. An item is low stock when quantity is at or below its threshold. |
| `GET /items?q=bolts&tag=tools&low_stock=true&location_id=<uuid>` | Filters combine. `q` searches words in name and description with PostgreSQL full-text search. `tag` matches a normalized tag and `location_id` matches the immediate location. |
| `PATCH /items/{item}/quantity` | Apply a signed, nonzero integer `delta` in one database update. PostgreSQL rejects negative or overflowing totals. |

Collections and items support the same CRUD methods and success codes as Botany. Put an item with the new absolute quantity to replace its stock count. Apply a delta for a relative adjustment that preserves concurrent increments or decrements. Each successful delta request applies once. Search uses a generated `tsvector` and GIN indexes for full-text and tags, plus B-tree indexes for workspace/location and low-stock lists.

## Cassetto

The private phone vault lives at `#/cassetto`. Every route under `/api/v1/cassetto/` requires a Personal session. Cassetto access and workspace ownership are required for files, metadata, albums and storage counts. For media and ZIP downloads the ticket issuer sets a ten-minute, HttpOnly, same-site session cookie scoped to Cassetto. Native requests must pass session resolution, HMAC validation, expiry, and workspace ownership checks.

List files with `GET items` using `page`, `page_size` (36 by default, maximum 100), `storage`, `kind`, `album_id`, `tag` and `q`. Cloud Vault counts verified backups. Local Cache counts files kept locally, so some files appear in both. Waiting to Sync includes uploads in progress and files awaiting another attempt. The gallery checks the total size of a selection against the latest available space before uploading. Space is shared, but item counts and tags are private.

`GET tags` lists tags by item count, then alphabetically. Rename a tag with `PATCH tags/{tag}` and `{"tag":"travel"}`. Matching tags combine. `DELETE tags/{tag}` removes the tag from every item in your library without deleting files.

Upload one multipart `file` per request to `upload` or `items/upload`. The browser sends the lowercase SHA-256 of the file in `X-File-Sha256`. Older clients can omit it. Invalid digest syntax returns 400. A mismatch or unreadable media returns 422. Images over 50 megapixels receive a header check only. Video validation decodes one frame. Optional fields are `album_id`, RFC 3339 `taken_at`, comma-separated `tags` and `note`. Use `PATCH items/{id}` to save a tag array and note together and receive the updated item. Use `POST items/batch-tags` with `item_ids` (1–100), `add` and `remove` arrays. A 201 means a local original and metadata have been saved. A 200 with `duplicate` means that workspace already holds the digest. Keep important originals until the cloud copy is confirmed. The gallery uses JPEG previews up to 360 pixels for JPEG, PNG, GIF and WebP input up to 50 megapixels. Other formats retain their originals and use a type indicator. Deleting a vault item removes the index and local files. Existing encrypted remote objects remain on the provider.

The single replica uses a 40 GiB local-path volume. Keep `CASSETTO_PVC_BYTES` aligned with the claim if resizing. Uploads stop at 85% usage. During sync, Cassetto makes space for new uploads by keeping up to 70% of the cache budget in use when possible. Only files with verified cloud backups can lose their local copy. The worker retries staged and failed transfers once per minute within the configured window and cancels scheduled transfers at the end. Explicit reads, connection tests and manual sync can use LTE outside that window.

### LabOps contract

Use the internal Service host and the shared bearer token from the two strict-scope SealedSecrets. Both status and config expose `has_saved_remote` independently of the connection state. The endpoints under `/api/internal/cassetto/` use the following contract.

| Method and path | Behaviour |
| --- | --- |
| `GET status` | Aggregate counts, byte budgets, policy, last run, `last_verify_at`, `last_verify_status` and `last_verify_summary` |
| `POST verify` | Synchronous one-way cryptcheck of `synced` originals against the encrypted remote. Returns counts and item IDs. Evicted `cloud_only` files lack local originals and are excluded. An incomplete report returns 502 and preserves the last completed result. |
| `GET config` | Policy without credentials |
| `PUT config` | Partial updates to `sync_enabled`, `cloud_connected`, `timezone`, `window_start`, `window_end`, `bwlimit_kbps`, `hot_cache_cap_gb` and optional write-only remote configuration |
| `POST actions` | Set `action` to `test_remote`, `sync_now` or `evict_cache`. Queued actions return 202. |

Supply a complete rclone INI including a `[cassetto-crypt]` crypt remote and its backing remote. The provider must support checksums for `cryptcheck`. Use `encrypted_rclone_conf` for a base64 AES-256-GCM envelope containing a 12-byte nonce, ciphertext and tag, without additional authenticated data. The key is SHA-256 of the UTF-8 prefix `cassetto:rclone:v1:` followed by the session secret. The alternative `rclone_conf` string travels in clear over HTTP and is encrypted on receipt. Use it only over a protected transport. Save the original rclone configuration securely and re-provision it when rotating `SESSION_SECRET`. Changing crypt credentials or target can strand cloud-only files. Back up PostgreSQL and the volume together.

## Local development and verification

Use Go 1.26 or later. Dependencies are vendored for offline builds and tests.

```sh
go test -count=1 ./...
make validate
```

The default suite uses in-memory stores and in-process HTTP responses. To exercise the embedded migrations and database-backed routes, set `DATABASE_URL` to a disposable local PostgreSQL database where the login can create a schema. The integration test creates and removes an isolated test schema.

```sh
DATABASE_URL='postgres://home_keep:dev-password@127.0.0.1:5432/home_keep?sslmode=disable' \
  go test -count=1 -run '^TestPostgreSQLAPI$' ./internal/httpapi
```

For a local server, provision an empty `home_keep` database owned by the `home_keep` login. Run `CASSETTO_DATA_DIR="$HOME/.local/share/cassetto" PG_PASSWORD='<local password>' PERSONAL_ENABLED=true go run ./cmd/server` and call `http://localhost:8080/api/v1/workspace`. The expected Host for local API requests is `localhost:8080`; use `PUBLIC_ORIGIN=http://127.0.0.1:8080` for clients that connect by IP.

| Settings | Defaults |
| --- | --- |
| `BIND_HOST`, `PORT`, `PUBLIC_ORIGIN` | `127.0.0.1`, `8080`, and `http://localhost:$PORT` |
| `PERSONAL_ENABLED` | `false` |
| `PERSONAL_ALLOW_INSECURE_HTTP` | `false` |
| `DATABASE_URL` | Uses the `PG_*` settings when unset |
| `PG_HOST`, `PG_PORT`, `PG_DB`, `PG_USER` | `127.0.0.1`, `5432`, `home_keep`, `home_keep` |
| `PG_PASSWORD`, `PG_SSLMODE` | Unset password and `disable` for the preflight's cluster-local connection |
| `SESSION_SECRET` | At least 32 bytes, required for Cassetto tickets and cloud configuration |
| `HOME_KEEP_ADMIN_USER`, `HOME_KEEP_ADMIN_PASS` | Optional bootstrap credentials. Startup grants the named account admin rights without resetting an existing password. |
| `PUBLIC_REGISTRATION_ENABLED` | Defaults to false. Enables public registration only when Personal mode is also enabled. |
| `REDIS_ADDR`, `REDIS_USER`, `REDIS_PASSWORD` | Cache disabled, `home-keep`, unset password |
| `IOT_API_URL` | Set to the pi-mix service origin. |
| `ALERT_HOSTS` | Empty list |
| `CASSETTO_DATA_DIR`, `CASSETTO_PVC_BYTES` | Writable directory `/data/cassetto`, 42949672960 |
| `CASSETTO_OPS_HOSTS`, `CASSETTO_OPS_TOKEN` | Empty by default, disabling ops access |

## Cluster deployment

CI publishes AMD64 and ARM64 images to GHCR and updates the deployment tag. Sync the resulting manifest revision with pruning disabled. Verify the image, readiness and migration ledger. Configure ingress DNS and TLS for `PUBLIC_ORIGIN` and any `PUBLIC_ORIGIN_ALIASES`. Remove the insecure HTTP opt-in when enabling HTTPS. Align proxy prefixes, NetworkPolicy, persistent volume placement and service endpoints with the deployment.

The Dockerfile builds the React and TypeScript SPA and embeds it in the Go binary. The server revalidates the HTML shell and serves content-hashed assets with immutable cache headers. Chores publishes overdue recurring Home tasks through the Signal Bot polling contract. Vitals requires a Personal session.

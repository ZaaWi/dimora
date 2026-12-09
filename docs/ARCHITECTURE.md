# Dimora architecture

Dimora is a Go modular monolith for shared household organization and private personal records. It serves accounts, workspaces, Botany, Inventory, Chores and Vitals through the standard-library HTTP router. Each domain owns its HTTP handlers, records and PostgreSQL queries. `cmd/server` loads configuration, opens and migrates PostgreSQL, wires optional clients, and shuts down gracefully on SIGINT or SIGTERM.

## Workspaces and authentication

| Request | Workspace |
| --- | --- |
| No `Authorization` and no `X-Workspace` | Shared Home workspace |
| `X-Workspace: home` | Shared Home workspace. Any supplied token must still be valid. |
| Valid `Authorization: Bearer <token>` | The session owner's Personal workspace |
| `X-Workspace: personal` | The session owner's Personal workspace. A valid token is required. |

Home mode grants read and write access to clients on the trusted LAN, including permitted in-cluster callers. Keep the Traefik route on the LAN perimeter. Dimora validates the API host and browser origin against `PUBLIC_ORIGIN`. Anonymous clients can call the API directly from that trusted network.

Personal mode supports self-registration, login, session inspection and logout. Registration transactionally creates a user, their Personal workspace and their first session. PostgreSQL stores bcrypt password hashes and digests of random 256-bit session tokens. `SESSION_SECRET` keys the digests with HMAC-SHA-256 when configured. Sessions expire after seven days and logout revokes the supplied token. The auth handler bounds the number of concurrent password operations. Personal mode supports HTTP on loopback for local development. The LAN deployment explicitly sets `PERSONAL_ALLOW_INSECURE_HTTP=true` for its trusted LAN, where passwords and bearer tokens travel unencrypted. HTTPS deployments use an HTTPS public origin and Traefik's trusted forwarded scheme.

Every domain query scopes resources to the workspace resolved by middleware. Clients select a mode and the server resolves the actual workspace ID. Composite foreign keys bind child records and inventory location references to their workspace. Requests using another workspace's record ID return 404. Lists return JSON arrays and accept `limit` (default 50, maximum 100) and `offset` (default 0). Body-bearing writes require `application/json`. API responses use `Cache-Control: no-store` and carry `X-HomeKeep-Build`.

| Method and path | Contract |
| --- | --- |
| `POST /api/v1/auth/register` | Pass `username` and `password`. Username is normalized to lowercase and accepts 3–32 ASCII letters, digits or underscores. Passwords are 12–72 bytes. Returns 201 with `token`, `expires_at` and `workspace`. |
| `POST /api/v1/auth/login` | Same credentials and response shape. Returns 200. |
| `GET /api/v1/auth/me` | Return authentication status, mode, workspace and user. Anonymous requests report Home mode. |
| `DELETE /api/v1/auth/session` | Revoke the bearer token. Returns 204. |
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
| `GET /environment`, `GET /climate/state` | Room temperature, humidity and light. Nullable `dht11`, `ldr` and `mqtt_connected` fields account for cold starts and partial upstream availability. Sensor flags indicate readings older than 30 seconds or missing readings. |
| `GET /climate/history` | Requires `metric` (`sensor_temp_c`, `sensor_humidity_pct` or `sensor_analog`) and Unix-second `start` and `end` up to 90 days apart. `agg` is `avg` by default and also accepts `min`, `max` and `last`. Returns the pi-mix matrix and preserves the source and completion headers when available. |

Resource collections support GET and POST. Individual resources support GET, PUT and DELETE. Creation returns 201, PUT returns 200, and deletion returns 204. POSTing to `/complete` records one completion per successful call.

The climate client reads `/api/state`, `/api/status` and `/api/history` at `http://api-server.iot.svc.cluster.local:8080`. State and status refresh on demand. The client waits 20 seconds between refreshes and backs off for 20 seconds after an upstream failure. Concurrent identical requests share a fetch. During an upstream outage the last state can be served for up to five minutes with `degraded: true`. If no snapshot is usable, the climate route returns 502. History uses a 60-second in-memory cache with up to 32 entries. Upstream pi-mix supplies raw samples for ranges up to six hours, 15-minute rollups up to 30 days and hourly rollups for longer ranges. This is one shared room sensor feed. Plant `room` labels are descriptive. Climate fetches produce no PostgreSQL writes or upstream streams.

## Inventory

| Resource under `/api/v1/inventory` | Fields and behavior |
| --- | --- |
| `/locations`, `/locations/{location}` | A location has `name`, `kind` and `parent_id`. A `room` has no parent. `shelf` and `cabinet` belong to a room. `container` and `bin` belong to a shelf or cabinet. Deleting a location with children or items returns 409. |
| `/items`, `/items/{item}` | An item belongs to any valid location and has `name`, optional `description`, nonnegative integer `quantity`, optional `low_stock_threshold` and up to 20 normalized tags. An item is low stock when quantity is at or below its threshold. |
| `GET /items?q=bolts&tag=tools&low_stock=true&location_id=<uuid>` | Filters combine. `q` searches words in name and description with PostgreSQL full-text search. `tag` matches a normalized tag and `location_id` matches the immediate location. |
| `PATCH /items/{item}/quantity` | Apply a signed, nonzero integer `delta` in one database update. PostgreSQL rejects negative or overflowing totals. |

Collections and items support the same CRUD methods and success codes as Botany. Put an item with the new absolute quantity to replace its stock count. Apply a delta for a relative adjustment that preserves concurrent increments or decrements. Each successful delta request applies once. Search uses a generated `tsvector` and GIN indexes for full-text and tags, plus B-tree indexes for workspace/location and low-stock lists.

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

For a local server, provision an empty `home_keep` database owned by the `home_keep` login. Run `PG_PASSWORD='<local password>' PERSONAL_ENABLED=true go run ./cmd/server` and call `http://localhost:8080/api/v1/workspace`. The expected Host for local API requests is `localhost:8080`; use `PUBLIC_ORIGIN=http://127.0.0.1:8080` for clients that connect by IP.

| Settings | Defaults |
| --- | --- |
| `BIND_HOST`, `PORT`, `PUBLIC_ORIGIN` | `127.0.0.1`, `8080`, and `http://localhost:$PORT` |
| `PERSONAL_ENABLED` | `false` |
| `PERSONAL_ALLOW_INSECURE_HTTP` | `false` |
| `DATABASE_URL` | Uses the `PG_*` settings when unset |
| `PG_HOST`, `PG_PORT`, `PG_DB`, `PG_USER` | `127.0.0.1`, `5432`, `home_keep`, `home_keep` |
| `PG_PASSWORD`, `PG_SSLMODE` | Unset password and `disable` for the preflight's cluster-local connection |
| `SESSION_SECRET` | Optional session HMAC key, at least 32 bytes when set |
| `HOME_KEEP_ADMIN_USER`, `HOME_KEEP_ADMIN_PASS` | Optional pair that creates a bootstrap account if its username is available |
| `REDIS_ADDR`, `REDIS_USER`, `REDIS_PASSWORD` | Cache disabled, `home-keep`, unset password |
| `IOT_API_URL` | `http://api-server.iot.svc.cluster.local:8080` |

## Cluster deployment

The manifests target `vaio-server` and run the Go binary as UID and GID 65532 under restricted Pod Security. Build the `linux/amd64` image with Docker Buildx and import it into Vaio's K3s containerd before applying the manifest with its content-derived image tag. Apply `Secret/home-keep-secrets` directly to the cluster with `DATABASE_URL`, `SESSION_SECRET`, `HOME_KEEP_ADMIN_USER` and `HOME_KEEP_ADMIN_PASS`. PostgreSQL runs at `postgres.database.svc.cluster.local:5432`. The namespace carries `homelab/database-access: "true"`. NetworkPolicy admits Traefik, Signal Bot and LabOps on TCP 8080 and allows CoreDNS, PostgreSQL, Redis and the pi-mix API as egress peers. `ALERT_HOSTS` allows pollers to use the in-cluster service hostname for `/api/alerts`.

The standard Traefik Ingress matches `dimora.pi` and `home-keep.pi` on the `web` entrypoint. Resolve both hostnames to `192.168.10.189` on LAN clients. For HTTPS, terminate TLS at Traefik using a certificate valid for both hosts, set `PUBLIC_ORIGIN=https://dimora.pi` and `PUBLIC_ORIGIN_ALIASES=https://home-keep.pi`, and remove the HTTP opt-in. The existing LabOps CA is name-constrained to `labops.pi`.

The Dockerfile builds the React and TypeScript SPA and embeds it in the Go binary. The server revalidates the HTML shell and serves content-hashed assets with immutable cache headers. Chores publishes overdue recurring Home tasks through the Signal Bot polling contract. Vitals requires a Personal session.

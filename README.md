# Linkforge

A URL shortener with live click analytics, built incrementally as the course project for **Golang for developers**.

## Quick start

From the repository root with Docker Compose v2, start one server and both demo databases.

```bash
docker compose up -d --build --wait
curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
```

Open the [dashboard](http://127.0.0.1:8080/app/) or [Swagger UI](http://127.0.0.1:8080/docs/). Follow the [demo walkthrough](#demo-walkthrough) to create links and track clicks. On a machine without the source tree, [run the published image](#run-the-published-image) instead.

## Demo walkthrough

Use a fresh local demo with both databases, started from [source](#quick-start) or [GHCR](#run-the-published-image). Run Compose commands from its directory. The examples assume the aliases are free.

1. **Check readiness.** Run `docker compose ps`. PostgreSQL and MongoDB should be healthy. Open [healthz](http://127.0.0.1:8080/healthz) and [readyz](http://127.0.0.1:8080/readyz) to check the process and database connections.
2. **Authenticate.** Register and log in through [Swagger UI](#swagger-ui). Check that registration returns an ID, email and creation time. Authorize with the returned token. Sign in to the [dashboard](http://127.0.0.1:8080/app/) with the same account. Access tokens last 15 minutes.
3. **Create and manage links.** Try both successful examples of `POST /api/v1/links`. Keep the `go-docs` alias. Repeat the alias for `409 alias_taken` and submit the FTP example for `400 validation_failed`. List the links, fetch the auto-generated code, delete it and confirm it returns 404. Refresh the dashboard.
4. **Test expiry.** In **Create link**, enter `https://go.dev/`, alias `short-ttl` and a local expiration one or two minutes in the future. After that time, `curl -i http://127.0.0.1:8080/short-ttl` should return 410. A timestamp already in the past would fail at creation.
5. **Watch live clicks.** Open **Live clicks** and wait for the connection. Run these commands without following redirects. Expect two 302 responses with `Location: https://go.dev/doc/` and one 404. Only the two successful redirects should arrive over [WebSocket](#live-clicks).

   ```bash
   curl -i http://127.0.0.1:8080/go-docs
   curl -i http://127.0.0.1:8080/go-docs
   curl -i http://127.0.0.1:8080/never-created
   ```

6. **Compare counts.** In Swagger UI, call `GET /api/v1/links/{code}/stats` for `go-docs` with `granularity=hour` and then `day`. Each series should total two clicks. Compare `GET /api/v1/stats/top?n=5` with **Analytics**.
7. **Try the CLI.** Follow [API import](#import-into-the-running-service) to import two links with the same account. Expect `PONG` from `go run ./cmd/linkctl ping` and `https://go.dev/doc/` from `go run ./cmd/linkctl resolve go-docs`. TCP lookups do not record clicks. On a host without Go, copy a `linkctl` binary built for that host and replace `go run ./cmd/linkctl` with `./linkctl` in these commands and the import example.
8. **Inspect the server.** Check [metrics](http://127.0.0.1:6060/metrics) for `cache_hits_total` and `clicks_dropped_total`. Open [pprof](#pprof), inspect [HTTP logs](#http-request-logs) and compare with the [load test report](deploy/load/RESULTS.md). The optional [Prometheus](#prometheus) profile plots these counters.
9. **Test graceful shutdown.** Make a third redirect and immediately stop the app. Check for `stopped`, exit code 0 and three matching documents. Start the app again and refresh **Analytics**. The link still exists and the process counters start at zero.

   ```bash
   curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/go-docs && docker compose stop app
   docker compose logs --tail 10 app
   docker inspect -f '{{.State.ExitCode}}' "$(docker compose ps -a -q app)"
   docker compose exec -T mongo mongosh --quiet --eval \
     'db.getSiblingDB("linkforge").clicks.countDocuments({code:"go-docs"})'
   docker compose start app
   curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
   ```

10. **Show test evidence.** Open the GitHub Actions run summary and its `coverage` artifact. For a local run, use the [validation instructions](#validation) with a separate pair of disposable databases.

## Current state

Docker Compose runs PostgreSQL, MongoDB and one `linkforged` container. The app serves the TCP resolver on port 7070 and the [web dashboard](#web-dashboard), REST API and [WebSocket stream](#live-clicks) on port 8080. The optional [Prometheus](#prometheus) service collects metrics from port 6060. TCP and HTTP share the same link service and [sharded LRU cache](pkg/cache/sharded_lru.go). PostgreSQL stores links and accounts. MongoDB stores redirect clicks.

- `internal/base62` provides encoding, recursive encoding, padding, and decoding with overflow checks.
- `link.Service` implements `Shortener`: it creates links with generated codes or custom aliases, resolves links while checking expiry, lists an owner's links with cursor pagination, and checks ownership before deletion.
- `store.Store` implements `link.Store` using maps indexed by ID and code. The file-based CLI continues to use it for import and export.
- `postgres.LinkStore` and `postgres.UserStore` implement the consumer-owned persistence interfaces using `pgxpool`, parameterized SQL, and database-assigned IDs.
- `mongodb.ClickStore` writes click batches with one `InsertMany` and reads sorted, half-open time windows through a BSON document type.
- With `WithCodeGenerator`, the service obtains codes from the generator, passes ID zero to the store, and returns the store's assigned ID. It retries generated-code collisions up to three attempts; explicit aliases bypass the generator and are never retried. Without the option, the original ID-counter behavior remains. `WithClock` supplies a controllable clock for tests.
- Sentinel errors and `AliasError` support inspection with `errors.Is` and `errors.As`.
- `internal/config` loads and validates environment variables, joins configuration errors, and redacts credentials in structured logs.
- `internal/linkio` reads and writes JSON Lines and exports CSV with UTC timestamps and proper quoting.
- `linkctl` provides `import`, `export`, `config`, `version`, `ping` and `resolve` commands. Import links into the running service or keep them in a local JSON Lines file.
- `internal/transport/tcp` implements `transport.Server`: one goroutine per connection, a 4,096-byte request limit, a 60-second idle timeout, and TCP keep-alive every 30 seconds.
- `cache.LRU[K,V]` combines a map with `container/list` to keep a bounded cache in most-to-least-recently-used order.
- `cache.ShardedLRU[K,V]` partitions the total capacity among independent LRUs. The daemon uses up to 32 shards with a five-minute TTL. A full shard evicts its own least recently used entry even when another shard has room.
- `trie.Trie` indexes words by byte and returns prefix matches in ascending byte order, with an optional result limit.
- `topk.TopK` uses `container/heap` to retain the highest counts, breaking ties by the smaller key. Duplicate keys remain separate entries.
- `shortid.CodeGenerator` combines 19 random bits from an injected reader with a 16-bit counter to produce six-character base62 codes. The daemon configures it with `crypto/rand.Reader` and passes it to the service.
- `link.WithCache` accepts the consumer-owned `link.Cache` interface. `Resolve` checks context first, uses cache hits without reading the store, and checks expiry in both cases. Cache misses are filled only after a successful, unexpired store result, so expired links cannot evict valid cached entries. Successful deletion invalidates the cache; `Shorten` and `List` leave it alone. The service also works without a cache.

Tests cover real database operations, concurrent code generation, the TCP protocol and shutdown, both commands, the click pipeline, data structures, cache integration, and earlier homework regressions. See [Validation](#validation), [Complexity](#complexity), and [Benchmarks](#benchmarks).

The REST API supports registration, JWT login, link management, redirects and click statistics. Restarting the app resets the in-memory counters while stored click events remain in MongoDB. Links created by [API import](#import-into-the-running-service) appear in the owner's web dashboard and are available through the TCP resolver.

## Concurrency

- `Counters` starts one owner goroutine; only that goroutine accesses the map of hourly click counts.
- `Add`, `Series`, and `Top` send requests through a channel; queries receive results through buffered reply channels.
- `Pipeline` uses an `RWMutex` to protect its started/closed state and queue closure.
- `Submit` holds an `RLock` while checking the state and attempting to send. Producers and workers report queue depth after enqueue and dequeue. Sampling and updating the gauge happen under a separate lock to keep the last reading current.
- Only `Shutdown` closes the queue: it stops new submissions, then waits for workers to drain the queue and flush their final batches.
- If its context expires, `Shutdown` cancels the pipeline's write context; repeated calls wait for the same worker completion.
- Close `Counters` after the pipeline finishes; `Close` signals the owner goroutine and waits for it to exit.
- Each WebSocket has a single reader and a handler that writes events. Shutdown stops new subscriptions and waits for pending and authenticated connections to close. The daemon drains the pipeline before closing the click hub and counters.
- `LRU` protects its map and list with one `sync.Mutex` in every method, including `Get`, `Len`, and `Keys`.
- `ShardedLRU` hashes each key with `maphash.Comparable` and a seed fixed at construction. `Get`, `Put` and `Delete` lock only the selected shard. `Len` sums the shard sizes one at a time, so concurrent updates can occur between reads.
- `Service.Resolve`, `List`, and `Delete` support concurrent calls when the store, cache, and clock do. `Shorten` also supports concurrent calls when a concurrency-safe generator is configured; calls without that option must be serialized because they share the original ID counter.
- `shortid.CodeGenerator.Next` holds one mutex while reading random bytes and updating its counter. A generator must not be copied after first use.
- The PostgreSQL stores and MongoDB click store support concurrent use through their drivers. The original in-memory `store.Store` has no locks; its reads are safe together only while no caller mutates it.
- The TCP server protects its connection set, closed flag, and read-deadline changes with one mutex. This prevents an idle connection from overwriting the wakeup deadline set by `Shutdown`.
- TCP shutdown closes the listener, wakes idle connections, and waits for active commands to respond. When its deadline expires, it closes remaining connections and cancels their resolver context.

## Databases

PostgreSQL keeps links and users durable and enforces their uniqueness; MongoDB stores append-only click events, with a `(code, ts)` index for time-window queries and a 90-day TTL index on `ts` for retention.

- `users`: UUID primary key; unique `users_email_key` on `lower(email)` makes email identity case-insensitive.
- `links`: bigserial primary key; unique `code`; `links_owner_id_id_idx` on `(owner_id, id)` supports ordered cursor pagination.

Run `docker compose up -d --build --wait` for the local demo. The database containers share an internal network with the app. Neither database publishes a host port. Use the [development override](#running-the-resolver-locally) for a host process and a [separate project](#validation) for tests that erase data.

## Environment configuration

`linkforged` and `linkctl config` validate configuration from the environment. Values are trimmed. Unset, empty, and whitespace-only variables use the defaults below. Each credential also accepts a file path via `LF_PG_DSN_FILE`, `LF_MONGO_URI_FILE` or `LF_JWT_SECRET_FILE`. Supply exactly one source per credential. Empty, unreadable or oversized files (over 64 KiB) fail validation.

| Variable | Default | Validation |
|---|---|---|
| `LF_HTTP_ADDR` | `:8080` | `host:port`; numeric port from 1 to 65535 |
| `LF_ADMIN_ADDR` | `127.0.0.1:6060` | Private listener for [metrics](#prometheus) and [pprof](#pprof). Compose uses `:6060` inside the container. |
| `LF_TCP_ADDR` | `:7070` | `host:port`; numeric port from 1 to 65535 |
| `LF_PG_DSN` | Required | Nonempty in config; the daemon then parses it and checks the connection |
| `LF_MONGO_URI` | Required | The daemon connects to MongoDB, pings it and creates missing click indexes |
| `LF_JWT_SECRET` | Required | At least 32 bytes after trimming |
| `LF_CACHE_SIZE` | `100000` | Total entries across all shards. Must be positive. Values below 32 use one shard per entry. |
| `LF_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`, case-insensitive |

For example, using local demonstration values:

```bash
LF_PG_DSN='local-demo-dsn' \
LF_MONGO_URI='local-demo-uri' \
LF_JWT_SECRET="$(openssl rand -hex 32)" \
go run ./cmd/linkctl config
```

Success prints `config ok` to stdout. Configuration logs replace the three credentials with `[redacted]`. Invalid configuration returns all validation problems together and exit code 1. An invalid `LF_LOG_LEVEL` is a CLI usage error and returns code 2.

The `import`, `export`, `version`, `ping` and `resolve` commands work without database credentials or the JWT signing secret. They read `LF_LOG_LEVEL` for logging. Only `import -api` needs `LF_ACCESS_TOKEN`, the signed-in user's access token. Both TCP commands use `-addr` and default to `127.0.0.1:7070`.

## Import and export

The input file contains one target URL per line. Blank lines and comments starting with `#` after trimming are skipped. Surrounding whitespace is removed from URLs. Both LF and CRLF line endings are supported, and the final line does not need a newline. Choose exactly one destination, `-api` or `-db`.

### Import into the running service

With the local demo running, sign in through [Swagger UI](#swagger-ui) using `POST /api/v1/auth/login` and copy the raw `access_token` value. In Bash or Zsh, run the following commands from the repository root. Paste the token without quotes or a `Bearer` prefix when prompted. The terminal hides your input.

```bash
go run ./cmd/linkctl ping
printf 'https://go.dev/doc/\nhttps://example.org/\n' > demo-urls.txt
printf 'Access token: '
read -rs LF_ACCESS_TOKEN
printf '\n'
export LF_ACCESS_TOKEN
go run ./cmd/linkctl import -in demo-urls.txt -api http://localhost:8080
unset LF_ACCESS_TOKEN
```

Use the server origin for `-api`. Use HTTPS for remote servers. The command sends one authenticated `POST /api/v1/links` per target. A successful run prints the source line number and generated code for each link, followed by totals. For example, you might see

```text
line 1: k7D2mQ
line 2: uP5r8V
imported: 2
failed: 0
not attempted: 0
```

Run `go run ./cmd/linkctl resolve k7D2mQ` with the first code from your output. It should print `https://go.dev/doc/`. Look for the same links in **Links** in the dashboard or call `GET /api/v1/links` in Swagger UI while signed in as the same user.

The CLI skips rejected targets and reports the input line on stderr. It stops on authentication failures, redirects, service errors, malformed responses or network failures. Each request has a ten-second timeout. Completed links remain in the service. If a response was lost, check the owner's link list before resuming to avoid duplicates. The CLI never retries a POST automatically. Any failed or unattempted target gives exit code 1. Invalid arguments or a missing token give exit code 2.

### Local file import and export

```bash
printf 'https://example.com\nhttps://go.dev\n' > urls.txt
go run ./cmd/linkctl import -in urls.txt -db links.jsonl
go run ./cmd/linkctl export -db links.jsonl
```

The import prints:

```text
imported: 2
skipped: 0
```

`links.jsonl` stores one JSON-encoded `link.Link` per line. Import loads existing links, assigns new IDs after the current maximum, and saves the complete list. A missing database file starts an empty database. Imported links belong to owner `cli`. This mode and CSV export work independently of the running service.

Export writes CSV to stdout by default. To write a file instead:

```bash
go run ./cmd/linkctl export -db links.jsonl -out links.csv
```

The CSV header is `id,code,target,owner_id,created_at,expires_at`. Timestamps use RFC 3339 in UTC; links without an expiry have an empty `expires_at`. An empty database exports just the header.

Invalid targets are counted as skipped while valid targets are saved. Import then returns code 1 if any targets were skipped. Cancellation before saving leaves the database unchanged. Program exit codes are 0 for success, 1 for operational failure or skipped targets, and 2 for incorrect command usage. With `go run`, Go also prints `exit status N` when the program exits unsuccessfully.

Results and CSV go to stdout; usage messages, errors, and structured `slog` logs go to stderr. Import logs its start and finish at `info`, skipped targets at `warn` with `line` and `error`, and imported targets at `debug`.

```bash
LF_LOG_LEVEL=debug go run ./cmd/linkctl import -in urls.txt -db links.jsonl
go run -ldflags '-X main.version=1.0.0' ./cmd/linkctl version
```

## Deployment and secrets

The default [Compose stack](compose.yaml) is for local development. PostgreSQL uses a demo password and MongoDB runs without authentication inside the isolated database network. The app and optional Prometheus publish ports on `127.0.0.1`. Keep Docker current and use a host firewall. [Docker's port publishing guidance](https://docs.docker.com/engine/network/port-publishing/) describes a loopback isolation issue in Engine versions before 28.

The one-shot `demo-key` container generates a random 32-byte signing key on first startup. Exit code 0 means initialization succeeded. The key survives restarts in the `demo-key` volume, mounted read-only by the app. After upgrading from the old fixed key, sign in again. Use `docker compose stop` to preserve the containers and database volumes.

For external databases, use the standalone [app configuration](compose.app.yaml) with [Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/). Prepare a private directory outside the repository with three files named `pg_dsn`, `mongo_uri` and `jwt_secret`. Use authenticated database connections with TLS and a separate random JWT key of at least 32 bytes. Generate the key once with `openssl rand -hex 32`. Ensure container UID 65532 can read the files. Keep the directory accessible only to the operator.

```bash
export LF_SECRETS_DIR="$HOME/.config/linkforge/secrets"
docker compose -f compose.app.yaml up -d --build --wait
curl -fsS http://127.0.0.1:8080/readyz
```

This standalone stack publishes HTTP on host loopback for a local HTTPS reverse proxy. It requires port 8080 to be free. TCP and diagnostics listen only inside the container. The app runs without Linux capabilities, with a read-only root filesystem and privilege escalation disabled. Recreate the app after rotating secrets.

### Run the published image

Use Docker with a Compose version that supports [`!reset`](https://docs.docker.com/reference/compose-file/merge/#reset-value) (tested with 2.31), a shell and `curl` on Linux or macOS. Once [CI has published the image](#private-images-in-github-container-registry), you can run the server without Go, a Dockerfile or a checkout.

1. Create an empty directory and copy [compose.ghcr.yaml](compose.ghcr.yaml) into it. Choose **one** base file from the same revision and put it alongside the override.

   | Setup | Base file | Additional requirements |
   |---|---|---|
   | Local demo with PostgreSQL and MongoDB | [compose.yaml](compose.yaml) | Free loopback ports 8080, 7070 and 6060. For optional monitoring, also copy [the Prometheus config](deploy/prometheus/prometheus.yml) to `deploy/prometheus/prometheus.yml`. |
   | App with external databases | [compose.app.yaml](compose.app.yaml) | Free loopback port 8080 and the [three secret files](#deployment-and-secrets). Set `LF_SECRETS_DIR` to their absolute directory. |

2. In this directory, create a file named `.env` with the following two lines. For external databases, change the first filename to `compose.app.yaml`. Compose reads this file on each run. The override removes the build step and selects the image. Leave `LF_IMAGE_TAG` unset in your shell so it does not override the file.

   ```dotenv
   COMPOSE_FILE=compose.yaml:compose.ghcr.yaml
   LF_IMAGE_TAG=latest
   ```

3. Sign in with a GitHub username that can read the private package. Enter a personal access token (classic) with `read:packages` at the password prompt. Keep the token out of `.env`. Run all remaining commands from this directory.

   ```bash
   docker login ghcr.io
   docker compose config --images
   docker compose pull
   docker compose up -d --no-build --pull never --wait
   docker compose ps
   curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
   ```

Expect `ghcr.io/al-bo/rd-linkforge:latest` in the image list and HTTP 200 with `{"status":"ready"}` once both databases respond. If readiness fails, check `docker compose logs --tail 50 app`. The demo also supports [the walkthrough](#demo-walkthrough).

### Upgrade and roll back

Use a published `sha-<full-commit-SHA>` tag to select a specific build. A pull of `latest` can select a different build later. Run the following steps in the deployment directory with the same Compose project and secrets.

1. Before changing versions, get the current release tag from the running container. This also works if you started with `latest`.

   ```bash
   docker inspect --format 'sha-{{index .Config.Labels "org.opencontainers.image.revision"}}' "$(docker compose ps -q app)"
   ```

2. Set `LF_IMAGE_TAG` in `.env` to the printed `sha-` tag. Confirm it contains the full 40-character revision. Cache that exact image and save the working configuration. Keep the backup private. Check that the previous release supports any schema changes and back up your databases before upgrading.

   ```bash
   docker compose pull app && cp .env .env.previous
   ```

3. Change only `LF_IMAGE_TAG` in `.env` to the new published tag. Pull it before replacing the running server. Expect a brief interruption while the single app container restarts.

   ```bash
   docker compose pull app &&
     docker compose up -d --no-deps --no-build --pull never --wait app &&
     curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
   ```

4. If the release fails, restore the saved version. Keep the previous image in the local cache until you finish verification. If it has been removed, run `docker compose pull app` after restoring `.env` and before restarting.

   ```bash
   cp .env.previous .env &&
     docker compose up -d --no-deps --no-build --pull never --wait app &&
     curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8080/readyz
   docker compose images app
   ```

Both operations replace only `app`. Check an existing link after each change. Database contents and migrations stay in place.

### What survives a restart

| State | After restarting or replacing only `app` |
|---|---|
| Accounts, password hashes, links, aliases and expiry dates | Remain in PostgreSQL. |
| Raw redirect clicks | Remain in MongoDB until the 90-day TTL expires. On SIGTERM the server attempts to flush the queue within 15 seconds. A forced stop can lose pending events. |
| Statistics and cache | Hourly and daily counts, top links, process metrics and the LRU reset. The server does not replay stored clicks into the counters. |
| Access tokens and live connections | Unexpired tokens still work with the same signing key. TCP and WebSocket connections close. The dashboard reconnects without replaying missed events. |
| Signing key and monitoring history | The demo keeps the key in `demo-key` and optional Prometheus history in `prometheus-data`. External deployments use the supplied key file. |

Use `docker compose stop` followed by `docker compose start` to pause and resume the local demo. The database images use **anonymous volumes**. After [`docker compose down`](https://docs.docker.com/reference/cli/docker/compose/down/) a subsequent `up` does not automatically reattach those volumes. Avoid `down` for upgrades. Adding `-v` also deletes attached volumes, including the demo key and any active monitoring volume. External databases are managed separately.

## Request limits

Both HTTP listeners use a 5-second header timeout, a 10-second read timeout, a 15-second write timeout, a 60-second idle timeout and a [MaxHeaderBytes](https://pkg.go.dev/net/http#Server) setting of 16 KiB. JSON bodies are limited to 1 MiB, including trailing whitespace. Invalid bodies return `400 validation_failed`. JSON responses include `Cache-Control: no-store`.

API calls and redirects give backend operations a 10-second context deadline. WebSocket sessions and pprof captures manage their own lifetimes. TCP lookups and response writes each have a 5-second deadline.

## Running the resolver locally

Start the databases, then run the daemon in your terminal. The local daemon and the Compose app use the same ports (6060, 7070 and 8080), so run one at a time.

```bash
docker compose -p rd-linkforge-dev -f compose.yaml -f compose.dev.yaml up -d --wait postgres mongo
export LF_PG_DSN=postgres://postgres:linkforge@127.0.0.1:5432/linkforge
export LF_MONGO_URI=mongodb://127.0.0.1:27017
export LF_JWT_SECRET="$(openssl rand -hex 32)"
export LF_TCP_ADDR=127.0.0.1:7070 LF_HTTP_ADDR=127.0.0.1:8080
go run ./cmd/linkforged
```

After the daemon logs `listening` for all three ports, run `go run ./cmd/linkctl ping` in another terminal. A successful check prints `PONG` and exits 0. The command exits 1 on a connection error, timeout or unexpected reply. Use `go run ./cmd/linkctl ping -addr HOST:PORT` for a different server.

You can now [import links through the API](#import-into-the-running-service) or insert a demonstration link directly into PostgreSQL.

```bash
docker compose -p rd-linkforge-dev -f compose.yaml -f compose.dev.yaml exec postgres psql -U postgres -d linkforge -c \
  "INSERT INTO links (code, target_url, owner_id) VALUES ('hello1', 'https://go.dev', 'u1') ON CONFLICT (code) DO NOTHING;"
go run ./cmd/linkctl resolve hello1
```

The lookup prints `https://go.dev`. Use `-addr HOST:PORT` before the code to select another server; the default is `127.0.0.1:7070`. A successful lookup prints only the target URL to stdout and exits 0. An unknown or expired code prints `resolver answered: ERR not_found` to stderr and exits 1; invalid arguments exit 2. The whole client command has a five-second timeout, and cancellation interrupts blocked network I/O. Responses are limited to 4,096 bytes including the newline; oversized or incomplete responses exit 1 without printing a target.

`linkforged` accepts no arguments: passing `-db` or any other argument exits 2. Invalid configuration, a failed PostgreSQL connection, or a failed migration exits 1. Connection and migration errors use the prefixes `connect to postgres:` and `migrate:`; DSNs and passwords are omitted from logs.

The daemon writes JSON logs to stderr. Ctrl+C or SIGTERM starts a 15-second shutdown window for all three listeners and the click pipeline. A clean shutdown logs `stopped` and exits 0.

## TCP resolver and Docker

Requests and replies end in `\n`; `\r\n` is accepted, command names are case-sensitive, and whitespace separates words.

| Request | Response |
|---|---|
| `PING` | `PONG` |
| `RESOLVE <code>` | `OK <target>` or `ERR not_found` |
| `QUIT` | Connection closes without a reply |

Invalid commands return `ERR bad_request` and keep the connection open; unexpected resolver errors return `ERR internal`. Requests exceeding 4,096 bytes including the newline return `ERR line_too_long` and close the connection.

The Dockerfile builds with Go 1.25, `CGO_ENABLED=0`, `-trimpath`, and `-ldflags="-s -w"`. The final `scratch` image contains the static binary and a CA certificate bundle. It runs as UID/GID `65532:65532`, exposes ports 6060, 7070 and 8080, and uses exec-form `ENTRYPOINT ["/linkforged"]`.

Compose waits for the `postgres` and `mongo` health checks before starting `app`. On the host, use `localhost:7070` for TCP and `http://localhost:8080` for HTTP. The [readiness endpoint](http://localhost:8080/readyz) returns 200 when both databases respond and 503 if either check fails. The [OpenAPI document](http://localhost:8080/openapi.yaml) lists the HTTP routes.

```bash
docker compose up -d --build --wait
docker compose logs app
go run ./cmd/linkctl ping
curl -fsS --retry 5 --retry-connrefused http://localhost:8080/readyz
curl -fsS http://localhost:8080/openapi.yaml
docker compose exec postgres psql -U postgres -d linkforge -c \
  "INSERT INTO links (code, target_url, owner_id) VALUES ('hello1', 'https://go.dev', 'u1') ON CONFLICT (code) DO NOTHING;"
go run ./cmd/linkctl resolve hello1
curl -i http://localhost:8080/hello1
docker compose restart app
curl -fsS --retry 5 --retry-connrefused http://localhost:8080/readyz
go run ./cmd/linkctl resolve hello1
docker compose stop app
docker compose logs app
docker inspect -f '{{.State.ExitCode}}' "$(docker compose ps -a -q app)"
```

Both TCP lookups should print `https://go.dev`. The HTTP request to `/hello1` should return a 302 redirect to the same URL. Compose allows 20 seconds after SIGTERM so the daemon can finish requests and flush queued clicks to MongoDB. Look for `stopped` and exit code 0.

Run `docker compose stop` to keep the containers and data for another session. To delete the demo containers and their database volumes, run `docker compose down -v`.

## HTTP request logs

The daemon writes one JSON access record to stderr per public HTTP request. To follow the logs, run `docker compose logs -f --no-log-prefix app`. Open a short link to see a redirect like this one.

```json
{"time":"2026-12-15T10:00:00Z","level":"INFO","msg":"http request","method":"GET","route":"/{code}","status":302,"duration_ms":0.185}
```

The route is a chi template or `unmatched`. The access log omits short codes, query strings, headers, bodies, target URLs and client addresses. Failed operations may produce a separate diagnostic with a known error category or the Go error type. A successful WebSocket handshake is logged once with status `101` as soon as the connection upgrades. The private admin listener skips access logging.

Responses below 400 use `INFO`, 4xx responses use `WARN` and 5xx responses use `ERROR`. Set `LF_LOG_LEVEL=warn` to suppress successful requests during a load test. Prometheus continues to count all requests. Compose keeps up to three 10 MB log files for the app container.

## Prometheus

`linkforged` serves [raw metrics](http://127.0.0.1:6060/metrics) on the admin listener. With the local demo running, start the optional Prometheus server using the Compose profile below.

```bash
docker compose --profile monitoring up -d --no-deps --wait prometheus
curl -fsS http://127.0.0.1:6060/metrics
docker compose --profile monitoring exec prometheus promtool check config /etc/prometheus/prometheus.yml
```

Open [Targets](http://127.0.0.1:9090/targets) and look for `linkforge` with state **UP**. The [scrape configuration](deploy/prometheus/prometheus.yml) polls `app:6060/metrics` every five seconds. Compose publishes the admin port and the Prometheus UI only on the host loopback interface. Keep both ports private.

Open [Prometheus](http://127.0.0.1:9090/query) and run `up{job="linkforge"}`. A value of 1 means the last scrape succeeded. Open a short link several times, wait for the next scrape and try the queries below. Rates need at least two samples.

| Question | PromQL |
|---|---|
| How many redirects has this process served? | `http_requests_total{job="linkforge",route="/{code}",status="302"}` |
| How many successful redirects per second? | `sum(rate(http_requests_total{job="linkforge",route="/{code}",status="302"}[1m]))` |
| What is the estimated p99 redirect latency in milliseconds? | `1000 * histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{job="linkforge",route="/{code}",status="302"}[5m])))` |
| How often do HTTP and TCP lookups hit or miss the cache? | `cache_hits_total` and `cache_misses_total` |
| How many clicks are waiting for a worker? | `click_queue_depth` |
| How many clicks were rejected or lost on a storage error? | `clicks_dropped_total` |
| How many authenticated subscriptions are open? | `ws_connections` |
| How many live deliveries were skipped due to full subscriber queues? | `ws_messages_dropped_total` |

HTTP labels use route templates and status codes. A WebSocket upgrade contributes its handshake time to HTTP latency. The live delivery counter counts each missed subscriber separately. Those clicks have already been stored in MongoDB.

Application counters reset on restart. Prometheus stores its history in the `prometheus-data` volume. Use `docker compose --profile monitoring stop prometheus` to stop only the scraper and its UI.

## pprof

Open the [pprof index](http://127.0.0.1:6060/debug/pprof/) while `linkforged` is running. The admin listener serves profiles even when the optional Prometheus container is stopped. Keep this port private. The endpoints have no authentication and profiles can contain stack traces and process details.

Run these commands on the host. While the first command collects CPU samples, use Linkforge in another terminal or browser. An idle app may yield very few samples.

```bash
curl -fsS 'http://127.0.0.1:6060/debug/pprof/profile?seconds=10' -o cpu.prof
go tool pprof -top cpu.prof

curl -fsS http://127.0.0.1:6060/debug/pprof/heap -o heap.prof
go tool pprof -top -inuse_space heap.prof

curl -fsS 'http://127.0.0.1:6060/debug/pprof/goroutine?debug=1'
```

CPU samples show where the process spent CPU time during the capture. The heap profile estimates live allocations. The goroutine report groups current goroutines by stack. Only one CPU capture can run at a time. Shutting down the daemon stops active profiles so the click queue can drain.

## Redirect load test

The [17 December 2026 report](deploy/load/RESULTS.md) records three one-minute runs. All reached 5,000 valid redirects/s. One met the 5 ms client p99 target. MongoDB recorded all 910,922 measured clicks.

Run from the repository root with Python 3, Docker Compose (tested with 2.31) and Go for profile inspection. Allow about five minutes. The [runner](deploy/load/run.py) creates a separate Docker project with a single application instance, PostgreSQL, MongoDB and Prometheus. It removes the temporary stack and its volumes on exit.

```bash
make load-test
go tool pprof -top bin/load-test/cpu.prof
```

The [k6 scenario](deploy/load/redirects.js) cycles through 256 short codes created via REST. Each iteration requests one URL from the app on the Docker network and verifies both HTTP 302 and the expected `Location`. Redirect following is disabled. The [constant arrival rate](https://grafana.com/docs/k6/latest/using-k6/scenarios/executors/constant-arrival-rate/) is 5,100 requests/s to allow a small margin above the 5,000 RPS goal. The [test configuration](deploy/load/compose.yaml) uses `LF_LOG_LEVEL=warn` with click ingestion and metrics enabled.

After a 10-second warm-up, each of three 60-second runs must meet both targets individually. The runner calculates RPS from valid redirects and actual elapsed time. It checks p99 ≤ 5 ms using the client-side sum of [blocked time and HTTP request duration](https://grafana.com/docs/k6/latest/using-k6/metrics/reference/) per request. It also checks for skipped iterations and reconciles k6 responses, server counters, cache lookups and saved MongoDB clicks after the workers flush. A separate 16-second run captures a 10-second CPU profile.

`bin/load-test/results.json` contains the results for all five windows. A failed measured run results in a nonzero exit code. The warm-up and profiling windows are excluded from the performance decision.

## Web dashboard

With the service running, open [Linkforge](http://127.0.0.1:8080/app/). The root path redirects to `/app/`. The path `/app` remains available as a short link.

Select **Sign up** to register and sign in automatically, or **Sign in** to use an existing account. The browser keeps your email and access token in the tab’s `sessionStorage`. Sign out from the account menu to clear them. When the token expires, sign in again.

- **Links** lets you create a short link with an optional alias and expiration time, search and filter your links, copy a URL or delete a link. Enter expiration dates in local time.
- **Live clicks** displays up to 100 recent events received over the authenticated WebSocket since you opened the page. Open a short link in a new tab to try it. The dashboard reconnects automatically. Events missed during a disconnect are not replayed.
- **Analytics** shows clicks for one or all of your active links and ranks your top five. Choose 24 hours, 7 days or 30 days. Intervals use UTC and include the current hour or day. Counts come from the in-memory statistics API and reset when the server restarts.

Go embeds the [dashboard files](internal/transport/rest/ui), including [Alpine.js CSP](https://alpinejs.dev/advanced/csp) (`@alpinejs/csp` 3.17.6) and [Manrope](https://fontsource.org/fonts/manrope) (`@fontsource-variable/manrope` 5.3.2). The app serves all assets locally. Rebuild the Go binary after editing these files. No frontend build step is required.

## Swagger UI

With the service running, open [Swagger UI](http://127.0.0.1:8080/docs/). Keep the trailing slash. The path `/docs` is available as a short link. The Go binary includes the [UI files](internal/transport/rest/docs/swagger-ui/README.md) and serves the [OpenAPI document](internal/transport/rest/openapi.yaml) at `/openapi.yaml`. Requests use the same host and port as the page.

Expand an operation, select **Try it out**, edit the request and click **Execute**. These requests use the running service and its databases.

1. Register a test account with `POST /api/v1/auth/register`. Use a unique email and a password of 8 to 72 bytes.
2. Call `POST /api/v1/auth/login` with the same credentials. Copy the value of `access_token`.
3. Click **Authorize** and paste the token without quotes or the `Bearer` prefix. Confirm and close the dialog. Swagger UI adds the prefix for protected operations. Reloading the page clears the token.
4. In `POST /api/v1/links`, run **Generate a short code** and **Choose a custom alias**. Both return `201` when the alias is free. Repeat the alias for `409 alias_taken` or choose **Invalid target (400)** for `400 validation_failed`.
5. Open the short link in another tab to record a click. After the batch is saved, use its code in `GET /api/v1/links/{code}/stats`. To inspect the redirect itself, run `curl -i http://localhost:8080/go-docs` with your code. The browser follows redirects and can block external destinations.

## Live clicks

Connect to `ws://localhost:8080/ws/live` on the same server as the REST API. Use WSS over HTTPS. Browser requests must come from the same origin. The endpoint rejects query parameters.

1. Log in through [Swagger UI](#swagger-ui), copy the raw `access_token` and create a short link.
2. Open [the local service](http://localhost:8080/healthz) in a browser. Run this snippet in that page's developer console and paste the token into the prompt.

```js
function subscribe(token) {
  const socket = new WebSocket("/ws/live");
  socket.addEventListener("open", () => {
    socket.send(JSON.stringify({ Authorization: "Bearer " + token }));
  }, { once: true });
  socket.onmessage = event => console.log(JSON.parse(event.data));
  socket.onclose = event => console.log("Closed", event.code, event.reason);
  return socket;
}
const live = subscribe(prompt("Access token"));
```

3. Wait for `{"type":"ready"}`. Open your short link in another tab. The console should show one event such as `{"code":"go-docs","at":"2026-12-13T15:20:00Z"}`. Call `live.close()` to unsubscribe.

### Protocol

The first text message must be a JSON object containing only `{"Authorization":"Bearer <access_token>"}`. Send it within five seconds of opening the socket. The server verifies the JWT, subscribes to the subject's links, then sends the ready message. HTTP headers alone cannot authorize a subscription. After that, the client only receives events and handles WebSocket control frames.

| Close code | Meaning |
|---|---|
| `1008` | Missing, malformed, invalid or expired credentials, or another application message after authentication |
| `1009` | Message exceeds 4 KiB |
| `1001` | Server shutdown or stream closure |

After a token expires, log in again and open a new socket. The server accepts up to 512 connections, including at most 32 awaiting authentication. It returns HTTP 503 before upgrading when a limit is reached.

The [hub](internal/click/hub.go) delivers successful redirects after MongoDB accepts the batch, typically within about a second plus storage time. Each subscription has a 64-event buffer. A full buffer drops new events for that subscriber only. Delivery is local to the process and reconnecting does not replay missed events. Use the REST statistics to refresh counts.

## Private images in GitHub Container Registry

Only pushes to `main`, including merges, can publish an image. After `check`, `lint` and both [image checks](#validation) pass, the `publish` job builds and pushes `ghcr.io/al-bo/rd-linkforge:latest` and `ghcr.io/al-bo/rd-linkforge:sha-<full-commit-SHA>`. A newer push to `main` cancels the previous run.

Each image supports `linux/amd64` and `linux/arm64`. Go cross-compiles both binaries on the builder's native platform, so no QEMU setup is needed. The source and revision labels associate the image with this repository and its commit.

Publishing uses the workflow's automatic `GITHUB_TOKEN` with `packages: write`; no additional publishing secret is required. GHCR creates new packages as **private**, independently of the repository's visibility. Before publishing, CI checks package metadata and refuses a visible package whose visibility is not `private`; API errors other than 404 also stop publication. A 404 is allowed for first publication or a package the token cannot read, but existing packages still require write access. Keep the package private in its GitHub settings; public packages cannot be changed back to private. See [GitHub's visibility documentation](https://docs.github.com/en/packages/learn-github-packages/configuring-a-packages-access-control-and-visibility).

See [Run the published image](#run-the-published-image) for interactive login and [Upgrade and roll back](#upgrade-and-roll-back) for pinned releases. For a standalone pull with an existing `GHCR_TOKEN` that has `read:packages` access, use the following commands.

```bash
printf '%s' "$GHCR_TOKEN" | docker login ghcr.io -u al-bo --password-stdin
docker pull ghcr.io/al-bo/rd-linkforge:latest
```

If the package already exists but belongs to a different repository, grant this repository access under the package's **Manage Actions access** settings before publishing.

## Layout

```
cmd/
  linkctl/                  import, export, config, version, resolve, ping
  linkforged/               TCP resolver, REST API, admin listener, signal handling

Dockerfile                  multi-stage non-root service image
compose.yaml                PostgreSQL, MongoDB, and the TCP/HTTP service
compose.dev.yaml            optional local database ports for host development
compose.app.yaml            standalone app with external database secrets
compose.ghcr.yaml           published image override for either base stack
.dockerignore               exclude Git metadata, credentials, local data

pkg/                        reusable libraries — a separate Go module
  shortid/  Codec           base62 codec contract (placeholder)        M1
            Generator       code generator contract                    M4
            CodeGenerator   mutex, random bits + counter, base62       M4 / M7
  cache/    Cache[K,V]       cache contract                             M4
            LRU[K,V]        bounded map + doubly linked list           M4
            ShardedLRU[K,V] independently locked LRU shards            M10
  trie/     Trie            byte-based prefix index                    M4
  topk/     TopK, Item      bounded heap of ranked items               M4

internal/                   application code
  base62/                   base62 codec and recursive encoder         M1 / M2
  link/     Store           link persistence, declared by its consumer M1 / M7
            Shortener       the domain service behind every transport  M2
            Service         optional cache and code generator          M2 / M4 / M7
            Cache           lookup cache, declared by its consumer     M4
            CodeGenerator   short code source, declared by consumer    M7
  store/    Store           in-memory link storage                     M1 / M2
  store/postgres/           LinkStore, UserStore, embedded schema.sql  M7
  store/mongodb/            ClickStore, BSON documents, TTL index      M7
  click/    Ingester        non-blocking submission from the hot path  M5
            Store           append-only raw event persistence          M7
            Aggregator      time series and top-N queries              M5
            Publisher, Hub  per-owner WebSocket subscriptions          M9
  auth/     Issuer          access token minting                       M8
            Verifier        token validation for middleware            M8
            User            account model with database-assigned UUID  M7
            UserStore       account persistence                        M7
  transport/Server          uniform listener lifecycle                 M6 / M8
  transport/tcp/            TCP resolver and graceful shutdown         M6
  transport/rest/           REST API, redirects and live clicks        M8 / M9
  config/   Loader          environment-only configuration             M3
  linkio/                   text input, JSON Lines storage, CSV export M3
  observability/            Prometheus counters, gauges and histograms M10
```

The `pkg/` tree is a second module so that reusable libraries stay free of any dependency on application code; `go.work` ties the two together for local development. The libraries use only the standard library. `internal/link` imports `pkg/cache` only in tests, where `*cache.LRU[string, link.Link]` satisfies `link.Cache` without an adapter.

## Design rules

These hold for every milestone.

1. **Interfaces are declared by the consumer.** `link.Store` lives in `internal/link` because the shortener is what needs it — not beside any implementation. Constructors return concrete types.
2. **The dependency arrow points inwards.** `internal/link`, `internal/auth`, and `internal/click` may not import drivers or storage implementations. Domain packages do not import transports.
3. **Analytics never blocks a redirect.** `Ingester.Submit` drops events under saturation rather than applying backpressure.
4. **Every listener shares one lifecycle contract**, which is what makes a single coordinated graceful shutdown possible.

## Working on it

Run the application module's tests, including the homework tests, from the repository root:

```bash
go test ./...
```

Use `make test` to check both the application module and the separate `pkg` module with the race detector. Other development commands are:

```bash
make            # vet, lint and test both modules
make build
make test
make cover      # root module only
make bench
```

For Homework 7, keep the Go directives in `go.mod`, `go.work`, and `pkg/go.mod` at 1.25. The PostgreSQL and MongoDB drivers belong only to the root module; `pkg` remains standard-library-only. Do not run `go mod tidy` or `make tidy` for this homework: imports of the sibling `pkg` module are resolved through `go.work`.

Linting uses [golangci-lint](https://golangci-lint.run) (`brew install golangci-lint`). CI pins version `v2.15.0` for both modules; use the same version locally for consistent results.

## Complexity

Here, `n` is the number of cached entries, `N` is the number of retained heap items, `m` is the inserted or deleted word's byte length, `L` is the prefix's byte length, and `k` is the number of returned words. For trie traversal, `v` counts visited nodes below the prefix and `D` is the maximum byte length of a returned word. Hashing and comparing cache or heap keys is treated as constant time; longer keys add their hashing or comparison cost.

| Operation | Average / amortized time | Worst-case time |
|---|---|---|
| `LRU.Get` | `O(1)` | `O(n)` |
| `LRU.Put` | `O(1)` | `O(n)` |
| `Trie.Insert` | `O(m)` | `O(m)` |
| `Trie.Delete` | `O(m)` | `O(m)` |
| `Trie.WithPrefix` | `O(L + v + k·D)` | `O(L + v + k·D)` |
| `TopK.Add` | `O(log N)` | `O(log N)` |
| `TopK.Result` | `O(N log N)` | `O(N log N)` |

`LRU.Get` uses the map to find a `*list.Element` in average `O(1)` time. Moving that known element to the front of the doubly linked list changes a fixed number of pointers, so the combined operation remains average `O(1)`. The `O(n)` worst-case bounds account for pathological map collisions and, for insertion, map growth; list operations themselves remain `O(1)`.

`Trie.WithPrefix` first follows the `L` prefix bytes, then visits children in byte order until it has `k` results or exhausts the subtree. The traversal appends to and trims one shared byte buffer, with amortized constant work per edge; each node's 256 child slots are a constant factor. Only complete results are copied into strings, costing at most `O(k·D)` bytes overall. If the prefix itself fills the limit, the method returns before starting the traversal.

`Trie.Delete` records the path in `O(m)` temporary space and removes empty nodes from the leaf upwards, stopping at a stored word or a node with surviving children. Checking 256 child slots per node is a constant factor, so deletion takes `O(m)` time. Pruning releases unused branches for garbage collection and keeps later prefix searches from traversing deleted subtrees.

`TopK.Add` uses a heap push, or a pop followed by a push when replacing the worst retained item. A full heap rejects an item that is not better in `O(1)`; insertion and replacement are bounded by `O(log N)`. `Result` copies the retained items and sorts the copy in `O(N log N)` time, leaving the heap unchanged. Empty and single-item heaps take constant time.

## Benchmarks

Run the benchmarks in the library module from the repository root:

```bash
make bench
```

`BenchmarkLRUGetHit` cycles through 1,024 cached six-character string keys. Every lookup is a hit and moves its entry to the front of the LRU list. `BenchmarkTrieWithPrefix` builds 10,000 words (`alias-0000` through `alias-9999`) and queries `alias-0`, which matches 1,000 words. Its two cases return the first 10 matches or all matches. Both benchmarks use `b.Loop()` and `b.ReportAllocs()`; data preparation is outside the measured loop.

Recorded on 2026-11-15 with Go 1.27.2, macOS/arm64, and an Apple M2:

```text
cd pkg && go test -run '^$' -bench . -benchmem ./...
goos: darwin
goarch: arm64
pkg: github.com/al-bo/rd-linkforge/pkg/cache
cpu: Apple M2
BenchmarkLRUGetHit-8                       68030419         17.58 ns/op         0 B/op         0 allocs/op
PASS
ok      github.com/al-bo/rd-linkforge/pkg/cache       1.459s
PASS
ok      github.com/al-bo/rd-linkforge/pkg/shortid     0.274s
PASS
ok      github.com/al-bo/rd-linkforge/pkg/topk        0.284s
goos: darwin
goarch: arm64
pkg: github.com/al-bo/rd-linkforge/pkg/trie
cpu: Apple M2
BenchmarkTrieWithPrefix/limit_10-8           603356          2548 ns/op       656 B/op        15 allocs/op
BenchmarkTrieWithPrefix/unlimited-8           4353        262839 ns/op     51184 B/op      1011 allocs/op
PASS
ok      github.com/al-bo/rd-linkforge/pkg/trie        3.213s
```

The LRU hit performs no allocations. With a shared traversal buffer, the trie now uses 1,011 allocations for 1,000 matches, down from 1,121 in the previous implementation; limiting the result to 10 words uses 15 allocations. This run took about 263 microseconds for all matches and 2.5 microseconds for 10 matches. Timings depend on the machine and run.

## Validation

[GitHub Actions](.github/workflows/ci.yml) runs on pull requests, pushes to `main` and manual dispatches. Only the [publish job](#private-images-in-github-container-registry) can push images.

- **Go checks** run formatting, build, vet and lint for both modules. `make ci-cover` runs uncached tests with `-race` against fresh PostgreSQL 16 and MongoDB 7 containers. Root packages run sequentially (`-p 1`) because the daemon and store tests reset the same data.
- **Coverage** requires at least 75% of statements in `internal/` and 90% in `pkg/`. The [coverage check](.github/scripts/coverage.awk) counts covered statements across each directory and compares totals before rounding. The root report includes `cmd/`, which is excluded from the `internal/` threshold.
- **Images** build locally on the runners for `linux/amd64` and `linux/arm64`. Each build must match its target platform and stay within 20,000,000 bytes as measured by `docker image inspect`.

The run summary shows coverage and the size of each image. Download the `coverage` artifact within 14 days for the Go profiles, HTML reports and Markdown summary. Reports remain available when coverage falls below a threshold.

To reproduce the Go checks, run these commands from the repository root. **Use disposable databases only.** The tests truncate `links` and `users`, reset their IDs and drop the MongoDB `clicks` collection.

```bash
export LF_DEV_PG_PORT=15432 LF_DEV_MONGO_PORT=27018
docker compose -p rd-linkforge-test -f compose.yaml -f compose.dev.yaml up -d --wait postgres mongo
export LF_TEST_PG_DSN=postgres://postgres:linkforge@127.0.0.1:15432/linkforge
export LF_TEST_MONGO_URI=mongodb://127.0.0.1:27018
make vet lint build
gofmt -l .
make ci-cover
docker compose -p rd-linkforge-test -f compose.yaml -f compose.dev.yaml down -v
unset LF_TEST_PG_DSN LF_TEST_MONGO_URI LF_DEV_PG_PORT LF_DEV_MONGO_PORT
```

`gofmt -l .` should produce no output. `make ci-cover` requires both database variables and writes reports to `bin/coverage/`. Open `root.html` or `pkg.html` there to see coverage by source file. For local development without databases, `make test` skips integration tests when the corresponding variables are unset.

Coverage measured on 2026-12-15 with Go 1.27.2 using `go test -race -count=1 -p 1 -cover ./... ./pkg/...` against disposable PostgreSQL 16 and MongoDB 7 instances. All tests passed. The table includes the Homework 7 thresholds and the retained TCP and CLI thresholds.

| Package | Minimum | Measured |
|---|---:|---:|
| `internal/store/postgres` | 80% | 87.9% |
| `internal/store/mongodb` | 80% | 86.5% |
| `cmd/linkforged` | 60% | 79.3% |
| `internal/transport/tcp` | 80% | 91.1% |
| `cmd/linkctl` | 70% | 91.1% |

The store tests run against real databases and cover assigned IDs, uniqueness, concurrent inserts, pagination, cancellation, click time windows and indexes. The daemon integration test waits for three `listening` messages, exercises REST, TCP and the private metrics endpoint, then checks that three redirect clicks reached MongoDB after shutdown. Another test verifies listener cleanup when the admin port is occupied.

Service tests cover generator errors, aliases, retry limits, and store-assigned IDs, including 512 `Shorten` calls across 32 goroutines. The shared-generator test checks 2,048 unique codes with identical random bytes under `-race`.

The resolver client tests cover `PING` and `RESOLVE`, invalid arguments, unavailable servers, unexpected responses and cancellation of blocked reads. The CLI integration test imports a file through the REST handler with a signed JWT, checks ownership through the API and resolves the same link over TCP. Other tests cover incomplete imports, cancellation, rejection of redirects and keeping tokens out of command output.

Homework 4 requires at least 85% statement coverage in each new or extended library package. Recorded on 2026-11-15 with `cd pkg && go test -cover ./...`:

| Package | Minimum | Measured |
|---|---:|---:|
| `pkg/cache` | 85% | 90.3% |
| `pkg/trie` | 85% | 100.0% |
| `pkg/topk` | 85% | 100.0% |
| `pkg/shortid` | 85% | 88.9% |

Coverage requirements from Homework 3 still apply:

| Package | Minimum |
|---|---:|
| `internal/config` | 85% |
| `internal/linkio` | 80% |
| `cmd/linkctl` | 70% |

The tests use injected environment lookups, `t.TempDir()` for files, fixed readers for random bytes, and deterministic cancellation without `time.Sleep`. Test helpers call `t.Helper()`. The three original `hw2_test.go` files remain unchanged.

Library tests cover LRU eviction and recency, a nil cache returned for invalid capacity, trie insertion/deletion, branch pruning and byte ordering, bounded heap ranking and independent result copies, and the generator's reference codes, read errors, and counter wraparound. Cache integration tests cover hits and misses, expiry, context cancellation, store errors, deletion ordering, operation without a cache, and a real LRU passed to `WithCache`. Expired store results are checked to leave the cache unchanged and preserve valid LRU entries.

Regression tests cover complete and fragmented input reads, empty input, whitespace and comments, CRLF, missing final newlines, and wrapped reader errors. Service and store methods check context before accessing data or validating requests. A canceled `Shorten` does not consume an ID or reach the store, and `WithFirstID(0)` leaves the counter unchanged.

## Milestones

| # | Lessons | Scope |
|---|---|---|
| M0 | 1 | Toolchain, module layout, CI |
| M1 | 2–3 | base62 codec, `Link` model, in-memory store |
| M2 | 4–5 | Methods, interfaces, generics, error values |
| M3 | 6–7 | Files and `context`, CLI, `slog`, tests |
| M4 | 8–9 | LRU, byte trie, top-N heap, code generator, cache integration, benchmarks |
| M5 | 10–11 | Ingestion pipeline, worker pool, synchronisation |
| M6 | 12–13 | TCP resolver, graceful shutdown, Docker |
| M7 | 14 | PostgreSQL and MongoDB stores, generated codes, Compose integration |
| M8 | 15–16 | `net/http` first, then a framework; REST and Swagger |
| M9 | 17–19 | Validation, JWT and middleware, WebSockets |
| M10 | 20–21 | Production hardening and project defence |

# Snip — URL shortener

![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)
![Next.js](https://img.shields.io/badge/Next.js-16-black?logo=next.js)
![Postgres](https://img.shields.io/badge/Postgres-17-4169E1?logo=postgresql&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-distroless_~15MB-2496ED?logo=docker&logoColor=white)

A production-shaped URL shortener: **Go** backend, **Next.js + shadcn/ui**
frontend, **Neon Postgres** storage, **Clerk** sign-in. One binary serves the API, the
redirects, and the embedded web UI.

<p align="center">
  <img src="docs/home.png" alt="Shorten form with QR code and admin token" width="80%">
</p>
<p align="center">
  <img src="docs/stats.png" alt="Analytics: clicks per day, referrers, countries, devices, browsers" width="80%">
</p>

## Features

- **Base62 codes, not sequential IDs** — database IDs are passed through a
  bijective permutation (`id × prime mod 62⁷`, invertible via the modular
  inverse) before base62 encoding. Codes are collision-free without any
  coordination service, yet don't leak volume or allow enumeration.
- **Custom aliases** — `snip.example/my-launch`, first come first served,
  with a reserved-word list protecting app routes.
- **Click analytics** — device, browser, referrer host, country (when a CDN
  provides it), unique visitors via daily-rotating salted IP hashes (raw IPs
  never touch the database). Events are batched off the hot path: a buffered
  channel + one worker flushing with `COPY` and a single aggregated
  `UPDATE ... FROM unnest(...)` per batch. Crawlers, link-preview fetchers
  (Slack, WhatsApp, …) and `HEAD` probes are redirected but not counted, so
  sharing a link in a chat doesn't use up its clicks.
- **Rate limiting** — per-IP token buckets; strict on link creation
  (10/min), generous on redirects (50/s).
- **QR codes** — `GET /api/links/{code}/qr?size=512`, served with ETags and a
  day of cache; downloadable as a PNG from the UI.
- **Expiring URLs** — by timestamp and/or max click count; expired links
  serve `410 Gone`.
- **Accounts** — sign in with Clerk to create links, see them on every device,
  and manage them. Visitors never need an account. The server checks session
  tokens against Clerk's public keys, so it holds no Clerk secret. Leave the
  Clerk key out and the app runs without accounts.
- **Link management** — the owner can switch a link off and on, point it at a
  new destination (same short code, same analytics), or delete it. The admin
  token returned at creation does the same for scripts.
- **Read caching** — in-process LRU with 60s TTL, singleflight collapse of
  concurrent misses, and negative caching so unknown codes can't hammer
  Postgres.
- **Partitioned analytics** — `link_clicks` is range-partitioned by month;
  the server pre-creates partitions ahead of time. Old months can be dropped
  (or archived) in O(1).

## Architecture

```
                       ┌───────────────────────────────┐
  GET /abc123  ───────►│  Go server (one binary)       │
  POST /api/links ────►│  chi router                   │
  GET / (web UI) ─────►│  ├── embedded Next.js export  │
                       │  ├── LRU+TTL cache ──────────┐│
                       │  └── async click recorder    ││
                       └───────────────┬──────────────┼┘
                                       ▼              ▼ (miss/flush)
                              Neon Postgres, schema "shortener"
                              (links, link_clicks partitioned by month)
```

Everything for this app lives in a dedicated **`shortener` schema**, so it can
share a database with other projects. RLS is enabled with no policies, so only
the Go server (which connects as the table owner) can touch the data.

## Run locally

```bash
cp .env.example .env       # paste your Neon DATABASE_URL and Clerk key
make build                 # builds web UI, embeds it, compiles the binary
./bin/snip                 # http://localhost:8080
```

The schema applies itself at startup (idempotent migrations), so an empty
database Just Works.

For frontend iteration, run both dev servers (`make dev-api`, `make dev-web`)
— Next's dev server on :3000 proxies `/api/*` to the Go server on :8080.

## API

| Method | Path                    | Notes                                             |
| ------ | ----------------------- | ------------------------------------------------- |
| POST   | `/api/links`            | `{url, alias?, expires_in_minutes?, max_clicks?}`, signed in |
| GET    | `/api/links`            | Your own links, signed in                         |
| GET    | `/{code}`               | 302 redirect (+ analytics)                        |
| GET    | `/api/links/{code}`     | Link metadata                                     |
| GET    | `/api/links/{code}/stats` | Totals, 30-day series, breakdowns               |
| GET    | `/api/links/{code}/qr`  | PNG, `?size=64..2048`                             |
| PATCH  | `/api/links/{code}`     | `{url?, disabled?}`, owner or `X-Admin-Token`     |
| DELETE | `/api/links/{code}`     | Owner or `X-Admin-Token`                          |

"Signed in" means a Clerk session token in `Authorization: Bearer …`. Creation
also returns an `admin_token`, once; it manages that one link without a session,
and is the only credential when accounts are off. A wrong credential and an
unknown code get the same `404`.

## Tests

```bash
make test                      # Go: handlers, cache, recorder, config, base62
cd web && pnpm lint            # frontend lint
```

The HTTP layer is tested against an in-memory store, so the suite needs no
database. CI (`.github/workflows/ci.yml`) runs `go vet`, the Go tests with the
race detector, and the frontend lint and build on every push.

## Deploy

The Docker image is distroless, ~15 MB, and runs anywhere:

- **Render** — push to GitHub, create a Blueprint from `render.yaml`, paste
  `DATABASE_URL` and `NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY`. Free tier works
  (sleeps when idle).
- **Fly.io** — `fly launch --copy-config --no-deploy`, set secrets as
  commented in `fly.toml`, `fly deploy`. Pick the region next to the database.
- Anything else that runs a container: set `DATABASE_URL`, `BASE_URL`,
  `HASH_SECRET`, expose port 8080. For accounts, pass
  `NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY` both as a build argument and at runtime.

A Clerk *development* key (`pk_test_…`) works on any URL but is capped at 100
users. A *production* key (`pk_live_…`) needs a domain you own; Clerk does not
support `*.onrender.com` for those.

## Scaling notes (and honest current answers)

**Consistent hashing.** Not needed at this size — the app tier is stateless,
so any load balancer can spray requests randomly. Where consistent hashing
*would* enter: (1) sharding a distributed cache so each key lives on one node
(`hash(code) → cache node`), and (2) partitioning the keyspace across
databases. The bijective base62 scheme composes cleanly with that: shard by
`id mod N` before encoding, and codes stay collision-free across shards.

**Cache invalidation.** Current policy: 60s TTL + explicit invalidation on
create/delete in the local LRU. It's deliberately *not* distributed — a link
edit propagates within a minute, which is the right trade for redirects. If
multiple instances ever need instant invalidation, the upgrade path is Redis
pub/sub ("invalidate code X") consumed by every instance, still backed by
local LRUs — not moving reads to Redis.

**Read replicas.** Redirect traffic is ~100% reads and tolerates staleness,
so it's the textbook replica candidate: point the cache-miss lookup at a
replica connection string and keep writes (creates, click flushes) on the
primary. Neon offers read replicas; the code change is one extra pool in `store.New`.

**Partitioning.** Already real: `link_clicks` is range-partitioned by month
(`link_clicks_2026_07`, ...) with partitions pre-created by the server daily.
Analytics queries prune to relevant months, and retention is `DROP TABLE`,
not a million-row `DELETE`. The `links` table itself would shard by hash of
`id` only at billions of rows.

**Counter contention.** Click counts are folded in batches (one `UPDATE`
per link per flush interval, not per click), so a viral link generates ~20
row updates a minute instead of thousands. `max_clicks` enforcement reads the
cached count and is therefore approximate by design (worst case: TTL × QPS
overshoot); making it exact would mean a synchronous counter on the hot path
— wrong trade for a shortener.

## Why not Bazel?

Bazel pays off when many teams share one repo with cross-language dependency
graphs and remote build caching (that's why big monorepos use it). This repo
is one Go module and one Next app with a two-command build — `make build`
covers it, and the Dockerfile gives reproducible builds. Adding Bazel here
would be all maintenance, no leverage.

## Repo layout

```
cmd/server/          entrypoint
internal/base62/     bijective ID <-> code mapping
internal/config/     environment + .env loading
internal/auth/       Clerk session token verification
internal/store/      Postgres access (pgx), embedded migrations
internal/cache/      LRU + TTL + singleflight + negative caching
internal/analytics/  buffered batch click recorder
internal/httpapi/    router, handlers, rate limiting, UA parsing
internal/webui/      go:embed of the built frontend
migrations/          idempotent SQL schema (schema "shortener")
web/                 Next.js + shadcn/ui (static export)
.github/workflows/   CI
```

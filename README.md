# vihi-content-service

Serves the `content.v1` proto services (ContentService + InternalContentService) and,
since the service merges, also the absorbed **video domain** (`video.v1.VideoService` +
`video.v1.InternalVideoService`) and **interaction domain**
(`interaction.v1.InteractionService` + `interaction.v1.InternalInteractionService`)
from the same binary and port, plus the absorbed **link domain** (plain HTTP
share-link resolution/preview for vihi.now — no proto surface) and the absorbed
**feed domain** (`feed.v1.FeedService` + `feed.v1.InternalFeedService`), which
itself carries the previously-absorbed **search lane** (`search.v1.SearchService`).

## Merged video domain (`internal/video/...`)

The former standalone `vihi-video-service` now lives under `internal/video/` as
namespaced packages, behavior-preserving:

- Own database `vihi_video_db` via a second pool configured with `VIDEO_DB_*` /
  `VIDEO_DATABASE_URL` (the content DB stays on plain `DB_*`).
- Own migration set in `migrations-video/` (content's stays in `migrations/`).
  The image ships `/app/migrate-all.sh`, which runs BOTH sets against their own
  databases; the migrate init container should invoke it via
  `MIGRATION_COMMAND=/app/migrate-all.sh`.
- Own auth interceptor (`internal/video/middleware`) applied only to the video
  connect handlers.
- NATS publishers for `NATS_SUBJECT_PROCESSING`, `NATS_SUBJECT_STATUS`,
  `NATS_SUBJECT_SUBTITLE_REQUESTS`, and the account-deletion consumer with the
  exact durable `vihi-video-service-account-deletion` and saga
  `service_name: "video"`.
- S3/R2 upload sessions (`S3_*`), Redis cache (`REDIS_*`), media-token issuance
  (`MEDIA_CDN_AUTH_SECRET`, `MEDIA_CDN_DOMAIN`), caption tracks, sounds.
- `CONTENT_SERVICE_URL` keeps its env name but defaults to **self**
  (`http://127.0.0.1:$SERVICE_PORT`) since the content domain is in-process.
  `USER_SERVICE_URL` is shared with the content domain and required.

### Video-domain env (in addition to the pre-merge content env)

Required: `VIDEO_DB_HOST/PORT/USER/PASSWORD/NAME/SSLMODE` (or `VIDEO_DATABASE_URL`),
`S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY`, `S3_MEDIA_BUCKET`, `S3_VIDEO_INPUT_BUCKET`,
`S3_REGION`, `S3_ENDPOINT`, `REDIS_ADDR` (or sentinel envs), `NATS_SUBJECT_PROCESSING`,
`NATS_SUBJECT_STATUS`, `NATS_SUBJECT_SUBTITLE_REQUESTS`, `USER_SERVICE_URL`.
Optional: `VIDEO_DB_MAX_OPEN_CONNS`, `VIDEO_DB_MAX_IDLE_CONNS`,
`VIDEO_DB_CONN_MAX_LIFETIME`, `CONTENT_SERVICE_URL`/`CONTENT_SERVICE_TIMEOUT`,
`MEDIA_CDN_AUTH_SECRET`, `MEDIA_CDN_DOMAIN`, `MAX_VIDEO_SIZE`, `MAX_THUMBNAIL_SIZE`,
`DEFAULT_PAGE_SIZE`, `MAX_PAGE_SIZE`, `TRENDING_SOUNDS_MIN`,
`VIDEO_REDIS_KEY_PREFIX`, `VIDEO_REDIS_DB` (default 0; never falls back to the
shared `REDIS_DB`), `S3_USE_PATH_STYLE`, `S3_UPLOAD_EXPIRY`,
`S3_MULTIPART_SIZE`, `NATS_PUBLISH_TIMEOUT`, `NATS_REQUIRED_ACKS`,
`USER_SERVICE_TIMEOUT`, `USER_SERVICE_CACHE_TTL`.

## Merged interaction domain (`internal/interaction/...`)

The former standalone `vihi-interaction-service` now lives under
`internal/interaction/` as namespaced packages, behavior-preserving:

- Own database `vihi_interaction_db` (16 tables incl. `interaction_outbox_events`)
  via a third pool configured with `INTERACTION_DB_*` / `INTERACTION_DATABASE_URL`.
- Own migration set in `migrations-interaction/`; `/app/migrate-all.sh` runs it
  against the interaction DB alongside the content + video sets.
- Own auth interceptor (`internal/interaction/middleware`) applied only to the
  interaction connect handlers.
- Engagement-events NATS publisher on `NATS_SUBJECT_EVENTS`
  (default `vihi.interaction.engagement.events.v1`) fed by the interaction
  outbox dispatcher (same polling loop), plus the account-deletion consumer
  with the exact durable `vihi-interaction-service-account-deletion` and saga
  `service_name: "interaction"`.
- Guest-funnel analytics (`GetGuestFunnel`, internal-gated) and reports.
- Redis-backed rate limiting/caching on the shared `REDIS_*` connection env;
  the keyspace is namespaced per domain: `INTERACTION_REDIS_KEY_PREFIX`
  (default `interaction-service`) and `INTERACTION_REDIS_DB` (default 1, the
  standalone code default; the deployed standalone service set `REDIS_DB=0`,
  so the merged deployment must set `INTERACTION_REDIS_DB=0` to keep the live
  keyspace). Neither falls back to the shared `REDIS_KEY_PREFIX`/`REDIS_DB`.
- `CONTENT_SERVICE_URL` keeps its env name but defaults to **self**
  (`http://127.0.0.1:$SERVICE_PORT`); `USER_SERVICE_URL` keeps its env name.

### Interaction-domain env (in addition to the pre-merge content env)

Required: `INTERACTION_DB_HOST/PORT/USER/PASSWORD/NAME/SSLMODE` (or
`INTERACTION_DATABASE_URL`), `NATS_SUBJECT_EVENTS` (must be explicit in-cluster),
`USER_SERVICE_URL`, `REDIS_ADDR` (or sentinel envs).
Optional: `INTERACTION_DB_MAX_OPEN_CONNS`, `INTERACTION_DB_MAX_IDLE_CONNS`,
`INTERACTION_DB_CONN_MAX_LIFETIME`, `INTERACTION_REDIS_KEY_PREFIX`,
`INTERACTION_REDIS_DB`, `CONTENT_SERVICE_URL`/`CONTENT_SERVICE_TIMEOUT`,
`MAX_COMMENT_LENGTH`, `MAX_COMMENTS_PER_VIDEO`, `VIEW_SESSION_WINDOW`,
`LIKE_RATE_LIMIT`, `COMMENT_RATE_LIMIT`, `EVENT_BATCH_SIZE`,
`USER_SERVICE_TIMEOUT`, `USER_SERVICE_CACHE_TTL`.

## Merged link domain (`internal/link/...`)

The former standalone `vihi-link-service` now lives under `internal/link/` as
namespaced packages, behavior-preserving. It is a **plain HTTP** domain: its
handler is mounted ONLY on its actual route set (`/s/`, `/v/`, `/u/`,
`/api/short-links`, `/.well-known/*`, `/stores/*`, `/public/*`,
`/favicon.ico`) — never as a `/` fallback — so unmatched paths 404 at the mux
and `/metrics`, `/health` and `/ready` stay the merged process's own
handlers. Routes served:

- `GET /s/{code}` share redirect, `GET /v/{id}` content preview,
  `GET /u/{username|id}` profile preview
- `POST /api/short-links` (token-authenticated create),
  `GET /api/short-links/{code}/resolve`
- `GET /.well-known/assetlinks.json`, `GET /.well-known/apple-app-site-association`
- `GET /stores/android`, `GET /stores/ios`, `GET /favicon.ico`,
  `GET /public/{asset}` (static assets shipped in `public/`), `GET /metrics`

Domain wiring, behavior-preserving:

- Own database `vihi_share_link_db` via a fourth pool (pgx) configured with
  `LINK_DB_*` (the standalone service's plain `DB_*` names now belong to the
  content domain).
- Own migration set in `migrations-link/`; `/app/migrate-all.sh` runs it
  against the link DB alongside the content + video + interaction sets.
- Redis preview cache on the shared `REDIS_*` connection env with
  `LINK_REDIS_KEY_PREFIX` (default `link-service`, matching the standalone
  deployment's prefix) and `LINK_REDIS_DB` (default 0; never falls back to
  the shared `REDIS_DB`).
- Share-events NATS publisher on `NATS_SUBJECT_SHARE_EVENTS` (default
  `vihi.share.events.v1`; renamed from the standalone `NATS_SUBJECT_EVENTS`,
  which the interaction domain already reads for a different subject).
- Two cache-invalidation consumers with exact durables
  `link-service-content-cache-invalidator` (CONTENT_EVENTS) and
  `link-service-user-cache-invalidator` (USER_CHAT_EVENTS), derived from
  `LINK_NATS_DURABLE` (default `link-service` — do not change it).
- Account-deletion saga consumer with exact durable
  `vihi-link-service-account-deletion` and saga `service_name: "link_service"`,
  plus the content-tombstone cleanup consumer with exact durable
  `vihi-link-service-content-tombstone-cleanup`.
- `FEED_SERVICE_URL` keeps its env name but now defaults to **self**
  (`http://127.0.0.1:$SERVICE_PORT`) since the feed domain is in-process (same
  pod); the feed client keeps its circuit breaker. `USER_SERVICE_URL` keeps
  its env name (external service).

### Link-domain env (in addition to the pre-merge content env)

Required: `LINK_DB_HOST/PORT/USER/PASSWORD/NAME/SSLMODE`,
`NATS_SUBJECT_SHARE_EVENTS`, `NATS_SUBJECT_CONTENT_EVENTS`, `LINK_NATS_DURABLE`
(the latter three must be explicit in-cluster),
`USER_SERVICE_URL` (when `SHARE_CREATE_AUTH_ENABLED`, default on), `REDIS_ADDR`
(or sentinel envs) for the preview cache.
Optional: `FEED_SERVICE_URL` (defaults to self, in-process),
`LINK_DB_MAX_OPEN_CONNS`, `LINK_DB_MAX_IDLE_CONNS`,
`LINK_DB_CONN_MAX_LIFETIME`, `LINK_DB_CONN_MAX_IDLE_TIME`,
`LINK_REDIS_KEY_PREFIX`, `LINK_REDIS_DB`, `SHARE_BASE_URL`,
`SHARE_HOMEPAGE_REDIRECT_URL`,
`SHARE_SHORT_CODE_LEN`, `SHARE_RATE_LIMIT_CREATE_PER_MIN`,
`SHARE_RATE_LIMIT_REDIRECT_PER_MIN`, `SHARE_RATE_LIMIT_PREVIEW_PER_MIN`,
`SHARE_MAX_CREATE_BODY_BYTES`, `SHARE_VALIDATE_CONTENT_TIMEOUT`,
`SHARE_PREVIEW_CACHE_TTL`, `SHARE_PREVIEW_CACHE_STALE_TTL`,
`SHARE_CREATE_AUTH_ENABLED`, `FEED_SERVICE_TIMEOUT`,
`FEED_SERVICE_CB_FAILURE_THRESHOLD`, `FEED_SERVICE_CB_COOLDOWN`,
`USER_SERVICE_TIMEOUT`, `MEDIA_CDN_DOMAIN`, `MEDIA_CDN_AUTH_SECRET` (shared
with the video domain), `ANDROID_PACKAGE_NAME`, `ANDROID_SHA256_FINGERPRINTS`,
`APPLE_TEAM_ID`, `APPLE_BUNDLE_ID`, `OPEN_APP_DEEPLINK_TEMPLATE`,
`ANDROID_PLAY_STORE_URL`, `APPLE_APP_STORE_URL`.

## Merged feed domain (`internal/feed/...`)

The former standalone `vihi-feed-service` (which had already absorbed the
search service as `internal/search/...`) now lives under `internal/feed/` as
namespaced packages, behavior-preserving. It serves `feed.v1.FeedService`,
`feed.v1.InternalFeedService` and `search.v1.SearchService` on the merged mux.

- Own database `vihi_feed_db` via a fifth pool configured with `FEED_DB_*`
  (host/port/sslmode fall back to the content `DB_*`; credentials never do).
- Own migration set in `migrations-feed/`; `/app/migrate-all.sh` runs it
  against the feed DB alongside the other sets.
- Own Redis client on the shared `REDIS_*` connection env; the logical DB is
  `FEED_REDIS_DB` (default 0; never falls back to the shared `REDIS_DB`), the
  feed keyspace uses `FEED_REDIS_KEY_PREFIX` (default `feed-service`, matching
  the standalone deployment) and the embedded search lane keeps
  `SEARCH_REDIS_KEY_PREFIX` (default `search-service`). Rate-limit buckets stay on
  `RATE_LIMIT_KEY_PREFIX` (default `feed-service:rate-limit`) and
  `SEARCH_RATE_LIMIT_KEY_PREFIX`. Redis remains a SOFT dependency
  (degraded-not-failing on `/ready`).
- Own auth + rate-limit interceptor chains per lane (feed vs search).
- NATS: four pull consumers off durable base `NATS_DURABLE`
  (default `feed-service-group`) over `NATS_SUBJECT_EVENTS`,
  `NATS_SUBJECT_VIDEO_LIFECYCLE`, `NATS_SUBJECT_CONTENT_EVENTS`,
  `NATS_SUBJECT_USER_EVENTS` (the user-events durable derives to
  `feed-service-group-user`); plus TWO account-deletion participants with
  exact durables `vihi-feed-service-account-deletion-cleanup` (saga
  `service_name: "feed"`) and `vihi-search-service-account-deletion` (saga
  `service_name: "search"`). All names byte-exact from the standalone binary.
- feed-ml client config (`FEED_ML_*`) moves as-is; `FEED_ML_HOST` keeps
  pointing at the separately-deployed `feed-ml` Service.
- `CONTENT_SERVICE_URL` / `INTERACTION_SERVICE_URL` keep their env names but
  default to **self** (`http://127.0.0.1:$SERVICE_PORT`) since both domains
  are in-process; `USER_SERVICE_URL` / `LOCALIZATION_SERVICE_URL` keep their
  names (external), while the feed lane's user-service timeout is namespaced
  as `FEED_USER_SERVICE_TIMEOUT` (default 10s, feed's deployed value; the
  shared `USER_SERVICE_TIMEOUT` belongs to the content domain, which deploys
  5s). `SEARCH_SERVICE_URL` (discover trending searches) and the search
  lane's `FEED_SERVICE_URL` + `INTERACTION_SERVICE_URL` default to
  `SelfBaseURL()`, which resolves to the merged binary's own
  `SERVICE_HOST:SERVICE_PORT` (default 8016).
- `FEED_SERVICE_NAME` (default `feed-service`) is the domain's outbound
  `X-Service-Name` identity, mirroring `VIDEO_SERVICE_NAME` /
  `INTERACTION_SERVICE_NAME`; the search lane keeps `SEARCH_SERVICE_NAME`.
- Prometheus metrics (feed_*, search_* + process/go collectors) are exposed
  through the merged `/metrics` endpoint via the module's exposition hook.

### Feed-domain env (in addition to the pre-merge content env)

Required: `FEED_DB_USER`, `FEED_DB_PASSWORD` (host/port/sslmode fall back to
`DB_*`; `FEED_DB_NAME` defaults `vihi_feed_db`), `NATS_DURABLE`,
`NATS_SUBJECT_EVENTS`, `NATS_SUBJECT_VIDEO_LIFECYCLE`,
`NATS_SUBJECT_CONTENT_EVENTS`, `NATS_SUBJECT_USER_EVENTS` (all five must be
explicit in-cluster), `USER_SERVICE_URL`, `REDIS_ADDR` (or sentinel envs).
Optional: `FEED_DB_HOST/PORT/NAME/SSLMODE`, `FEED_DB_MAX_OPEN_CONNS`,
`FEED_DB_MAX_IDLE_CONNS`, `FEED_DB_CONN_MAX_LIFETIME`,
`FEED_DB_CONN_MAX_IDLE_TIME`, `FEED_REDIS_KEY_PREFIX`, `FEED_REDIS_DB`,
`FEED_SERVICE_NAME`, `FEED_USER_SERVICE_TIMEOUT`,
`CONTENT_SERVICE_URL`/`CONTENT_SERVICE_TIMEOUT`,
`INTERACTION_SERVICE_URL`/`INTERACTION_SERVICE_ENABLED`,
`LOCALIZATION_SERVICE_URL`/`LOCALIZATION_SERVICE_TIMEOUT`,
`SEARCH_SERVICE_URL`/`SEARCH_SERVICE_TIMEOUT`/`SEARCH_DISCOVER_ENABLED`,
`SHARE_LINK_BASE_URL`, all `FEED_*` feed-generation settings, all `FEED_ML_*`,
all `RATE_LIMIT_*` (feed lane), and the search lane's
`SEARCH_REDIS_KEY_PREFIX`, `SEARCH_RATE_LIMIT_KEY_PREFIX`,
`SEARCH_SERVICE_NAME`, `SEARCH_USER_SERVICE_TIMEOUT`, `CACHE_*`,
`MAX_QUERY_LENGTH`, `SEARCH_RATE_LIMIT_RPM/BURST`,
`AUTOCOMPLETE_RATE_LIMIT_RPM/BURST`.

## Migrations

- Content DB: `make migrate-up` (uses `DATABASE_URL`).
- Video DB: `make migrate-video-up` (uses `VIDEO_DATABASE_URL`).
- Interaction DB: `make migrate-interaction-up` (uses `INTERACTION_DATABASE_URL`).
- Link DB: `make migrate-link-up` (uses `LINK_DATABASE_URL`).
- Feed DB: `make migrate-feed-up` (uses `FEED_DATABASE_URL`).
- In-cluster: `MIGRATION_COMMAND=/app/migrate-all.sh` runs every set.

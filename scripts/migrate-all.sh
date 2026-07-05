#!/bin/sh
# Runs EVERY migration set shipped in this image, each against its own database:
#   /app/migrations              -> content DB     (DB_* env, vihi_content_db)
#   /app/migrations-video        -> video DB       (VIDEO_DB_* env, vihi_video_db)
#   /app/migrations-interaction  -> interaction DB (INTERACTION_DB_* env, vihi_interaction_db)
#   /app/migrations-link         -> link DB        (LINK_DB_* env, vihi_share_link_db)
#   /app/migrations-feed         -> feed DB        (FEED_DB_* env, vihi_feed_db)
#
# Intended to be invoked by the migrate init container via
#   MIGRATION_COMMAND=/app/migrate-all.sh
# (the shared db-init migrate.sh execs MIGRATION_COMMAND when set).
set -e

MIGRATE_BIN="${MIGRATE_BIN:-/usr/local/bin/migrate}"

url_encode() {
  # Encode every byte so generated usernames with reserved URL characters
  # cannot break postgres URL parsing. Passwords stay out of the URL so
  # driver errors do not echo secret material into pod logs.
  printf '%s' "$1" | od -An -tx1 -v | tr ' ' '\n' | awk 'NF { printf "%%%s", $1 }'
}

run_set() {
  # $1=label $2=path $3=host $4=port $5=name $6=sslmode $7=user $8=password
  label="$1"; path="$2"; host="$3"; port="$4"; name="$5"; sslmode="$6"; user="$7"; password="$8"
  echo "=== Running ${label} migrations (${path} -> ${name}) ==="
  if [ ! -d "$path" ]; then
    echo "ERROR: migration path ${path} not found" >&2
    exit 1
  fi
  user_esc=$(url_encode "$user")
  database_url="postgres://${user_esc}@${host}:${port}/${name}?sslmode=${sslmode}"
  PGPASSWORD="$password" "$MIGRATE_BIN" -verbose -path "$path" -database "$database_url" up
  echo "=== ${label} migrations complete ==="
}

# Content domain (primary DB of this service).
run_set "content" "/app/migrations" \
  "${DB_HOST:?DB_HOST is required}" \
  "${DB_PORT:-5432}" \
  "${DB_NAME:-vihi_content_db}" \
  "${DB_SSLMODE:-disable}" \
  "${DB_USER:?DB_USER is required}" \
  "${DB_PASSWORD:?DB_PASSWORD is required}"

# Absorbed video domain (keeps its OWN database).
run_set "video" "/app/migrations-video" \
  "${VIDEO_DB_HOST:-${DB_HOST}}" \
  "${VIDEO_DB_PORT:-${DB_PORT:-5432}}" \
  "${VIDEO_DB_NAME:-vihi_video_db}" \
  "${VIDEO_DB_SSLMODE:-${DB_SSLMODE:-disable}}" \
  "${VIDEO_DB_USER:?VIDEO_DB_USER is required}" \
  "${VIDEO_DB_PASSWORD:?VIDEO_DB_PASSWORD is required}"

# Absorbed interaction domain (keeps its OWN database).
run_set "interaction" "/app/migrations-interaction" \
  "${INTERACTION_DB_HOST:-${DB_HOST}}" \
  "${INTERACTION_DB_PORT:-${DB_PORT:-5432}}" \
  "${INTERACTION_DB_NAME:-vihi_interaction_db}" \
  "${INTERACTION_DB_SSLMODE:-${DB_SSLMODE:-disable}}" \
  "${INTERACTION_DB_USER:?INTERACTION_DB_USER is required}" \
  "${INTERACTION_DB_PASSWORD:?INTERACTION_DB_PASSWORD is required}"

# Absorbed link domain (keeps its OWN database).
run_set "link" "/app/migrations-link" \
  "${LINK_DB_HOST:-${DB_HOST}}" \
  "${LINK_DB_PORT:-${DB_PORT:-5432}}" \
  "${LINK_DB_NAME:-vihi_share_link_db}" \
  "${LINK_DB_SSLMODE:-${DB_SSLMODE:-disable}}" \
  "${LINK_DB_USER:?LINK_DB_USER is required}" \
  "${LINK_DB_PASSWORD:?LINK_DB_PASSWORD is required}"

# Absorbed feed domain (keeps its OWN database).
run_set "feed" "/app/migrations-feed" \
  "${FEED_DB_HOST:-${DB_HOST}}" \
  "${FEED_DB_PORT:-${DB_PORT:-5432}}" \
  "${FEED_DB_NAME:-vihi_feed_db}" \
  "${FEED_DB_SSLMODE:-${DB_SSLMODE:-disable}}" \
  "${FEED_DB_USER:?FEED_DB_USER is required}" \
  "${FEED_DB_PASSWORD:?FEED_DB_PASSWORD is required}"

echo "=== All migration sets complete ==="

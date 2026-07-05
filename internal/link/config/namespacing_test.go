package config

import "testing"

func setLinkBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("LINK_DB_USER", "user")
	t.Setenv("LINK_DB_PASSWORD", "secret")
	t.Setenv("REDIS_ADDR", "localhost:6379")
}

// The link domain shares a process with content; its logical Redis DB must
// come from the LINK_-namespaced env var and must NOT fall back to the shared
// REDIS_DB (the absorbed domains had divergent standalone defaults).
func TestLinkNamespacedRedisDBIgnoresSharedEnv(t *testing.T) {
	setLinkBaseEnv(t)
	t.Setenv("REDIS_DB", "7")
	t.Setenv("LINK_REDIS_DB", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Redis.DB != 0 {
		t.Fatalf("Redis.DB: expected standalone default 0 (no fallback to REDIS_DB), got %d", cfg.Redis.DB)
	}
}

func TestLinkNamespacedRedisDBOverride(t *testing.T) {
	setLinkBaseEnv(t)
	t.Setenv("LINK_REDIS_DB", "4")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Redis.DB != 4 {
		t.Fatalf("Redis.DB: expected LINK_REDIS_DB override 4, got %d", cfg.Redis.DB)
	}
}

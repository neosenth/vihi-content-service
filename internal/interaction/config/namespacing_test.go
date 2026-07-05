package config

import "testing"

func setInteractionBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("INTERACTION_DATABASE_URL", "postgres://vihi:vihi@localhost:5432/vihi_interaction_db?sslmode=disable")
	t.Setenv("NATS_SERVERS", "nats://localhost:4222")
	t.Setenv("NATS_AUTH_TOKEN", "token")
	t.Setenv("USER_SERVICE_URL", "http://localhost:8001")
	t.Setenv("REDIS_ADDR", "localhost:6379")
}

// The interaction domain shares a process with content; its Redis key prefix,
// logical Redis DB and outbound X-Service-Name identity must come from
// INTERACTION_-namespaced env vars and must NOT fall back to the shared
// REDIS_KEY_PREFIX / REDIS_DB / SERVICE_NAME (which the content domain owns).
func TestInteractionNamespacedDefaultsIgnoreSharedEnv(t *testing.T) {
	setInteractionBaseEnv(t)
	t.Setenv("REDIS_KEY_PREFIX", "content-service")
	t.Setenv("REDIS_DB", "7")
	t.Setenv("SERVICE_NAME", "content-service")
	t.Setenv("INTERACTION_REDIS_KEY_PREFIX", "")
	t.Setenv("INTERACTION_REDIS_DB", "")
	t.Setenv("INTERACTION_SERVICE_NAME", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Redis.KeyPrefix != "interaction-service" {
		t.Fatalf("KeyPrefix: expected default interaction-service (no fallback to REDIS_KEY_PREFIX), got %q", cfg.Redis.KeyPrefix)
	}
	// The interaction domain is the one domain whose standalone code default
	// is Redis DB 1 (every other domain defaults to 0); it must keep that
	// default and never read the shared REDIS_DB.
	if cfg.Redis.DB != 1 {
		t.Fatalf("Redis.DB: expected standalone default 1 (no fallback to REDIS_DB), got %d", cfg.Redis.DB)
	}
	if cfg.Service.ServiceName != "interaction-service" {
		t.Fatalf("ServiceName: expected default interaction-service (no fallback to SERVICE_NAME), got %q", cfg.Service.ServiceName)
	}
}

func TestInteractionNamespacedEnvOverrides(t *testing.T) {
	setInteractionBaseEnv(t)
	t.Setenv("INTERACTION_REDIS_KEY_PREFIX", "interaction-custom")
	t.Setenv("INTERACTION_REDIS_DB", "0")
	t.Setenv("INTERACTION_SERVICE_NAME", "interaction-custom-name")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Redis.KeyPrefix != "interaction-custom" {
		t.Fatalf("KeyPrefix: expected interaction-custom, got %q", cfg.Redis.KeyPrefix)
	}
	if cfg.Redis.DB != 0 {
		t.Fatalf("Redis.DB: expected INTERACTION_REDIS_DB override 0 (the deployed value), got %d", cfg.Redis.DB)
	}
	if cfg.Service.ServiceName != "interaction-custom-name" {
		t.Fatalf("ServiceName: expected interaction-custom-name, got %q", cfg.Service.ServiceName)
	}
}

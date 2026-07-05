package config

import "testing"

func setVideoBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("S3_ACCESS_KEY_ID", "key")
	t.Setenv("S3_SECRET_ACCESS_KEY", "secret")
	t.Setenv("VIDEO_DATABASE_URL", "postgres://vihi:vihi@localhost:5432/vihi_video_db?sslmode=disable")
	t.Setenv("NATS_SERVERS", "nats://localhost:4222")
	t.Setenv("NATS_AUTH_TOKEN", "token")
	t.Setenv("USER_SERVICE_URL", "http://localhost:8001")
	t.Setenv("REDIS_ADDR", "localhost:6379")
}

// The video domain shares a process with content; its Redis key prefix,
// logical Redis DB and outbound X-Service-Name identity must come from
// VIDEO_-namespaced env vars and must NOT fall back to the shared
// REDIS_KEY_PREFIX / REDIS_DB / SERVICE_NAME (which the content domain owns).
func TestVideoNamespacedDefaultsIgnoreSharedEnv(t *testing.T) {
	setVideoBaseEnv(t)
	t.Setenv("REDIS_KEY_PREFIX", "content-service")
	t.Setenv("REDIS_DB", "7")
	t.Setenv("SERVICE_NAME", "content-service")
	t.Setenv("VIDEO_REDIS_KEY_PREFIX", "")
	t.Setenv("VIDEO_REDIS_DB", "")
	t.Setenv("VIDEO_SERVICE_NAME", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Redis.KeyPrefix != "video-service" {
		t.Fatalf("KeyPrefix: expected default video-service (no fallback to REDIS_KEY_PREFIX), got %q", cfg.Redis.KeyPrefix)
	}
	if cfg.Redis.DB != 0 {
		t.Fatalf("Redis.DB: expected standalone default 0 (no fallback to REDIS_DB), got %d", cfg.Redis.DB)
	}
	if cfg.Service.ServiceName != "video-service" {
		t.Fatalf("ServiceName: expected default video-service (no fallback to SERVICE_NAME), got %q", cfg.Service.ServiceName)
	}
}

func TestVideoNamespacedEnvOverrides(t *testing.T) {
	setVideoBaseEnv(t)
	t.Setenv("VIDEO_REDIS_KEY_PREFIX", "video-custom")
	t.Setenv("VIDEO_REDIS_DB", "3")
	t.Setenv("VIDEO_SERVICE_NAME", "video-custom-name")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Redis.KeyPrefix != "video-custom" {
		t.Fatalf("KeyPrefix: expected video-custom, got %q", cfg.Redis.KeyPrefix)
	}
	if cfg.Redis.DB != 3 {
		t.Fatalf("Redis.DB: expected VIDEO_REDIS_DB override 3, got %d", cfg.Redis.DB)
	}
	if cfg.Service.ServiceName != "video-custom-name" {
		t.Fatalf("ServiceName: expected video-custom-name, got %q", cfg.Service.ServiceName)
	}
}

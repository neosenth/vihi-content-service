package config

import "testing"

func TestValidateRequiresExplicitVideoDependenciesInCluster(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("USER_SERVICE_URL", "")
	t.Setenv("CONTENT_SERVICE_URL", "")
	t.Setenv("NATS_SUBJECT_PROCESSING", "")
	t.Setenv("NATS_SUBJECT_STATUS", "")
	t.Setenv("NATS_SUBJECT_SUBTITLE_REQUESTS", "")

	cfg := &Config{
		S3: S3Config{
			AccessKeyID:      "key",
			SecretAccessKey:  "secret",
			MediaBucket:      "bucket",
			VideoInputBucket: "input",
			Region:           "auto",
		},
		Database: DatabaseConfig{URL: "postgres://db", MaxOpenConns: 1, MaxIdleConns: 1},
		NATS: NATSConfig{
			Servers:           []string{"nats://nats:4222"},
			AuthToken:         "token",
			ProcessingSubject: "vihi.video.lifecycle.events.v1",
			StatusSubject:     "vihi.video.processing.events.v1",
			SubtitleSubject:   "vihi.localization.subtitles.requested.v1",
		},
		Server: ServerConfig{Port: 8002, Host: "0.0.0.0"},
		Service: ServiceConfig{
			MaxVideoSize:     1,
			MaxThumbnailSize: 1,
			DefaultPageSize:  20,
			MaxPageSize:      100,
		},
		Redis:          RedisConfig{Mode: "standalone", Addr: "redis:6379"},
		UserService:    UserServiceConfig{URL: "http://localhost:8001"},
		ContentService: ContentServiceConfig{URL: "http://localhost:8016"},
	}

	if err := cfg.validate(); err == nil {
		t.Fatal("expected validation error when video dependencies are not explicitly configured in Kubernetes")
	}
}

func TestValidateAllowsClusterVideoDependencies(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("USER_SERVICE_URL", "http://user-service:8001")
	t.Setenv("CONTENT_SERVICE_URL", "http://content-service:8016")
	t.Setenv("NATS_SUBJECT_PROCESSING", "vihi.video.lifecycle.events.v1")
	t.Setenv("NATS_SUBJECT_STATUS", "vihi.video.processing.events.v1")
	t.Setenv("NATS_SUBJECT_SUBTITLE_REQUESTS", "vihi.localization.subtitles.requested.v1")

	cfg := &Config{
		S3: S3Config{
			AccessKeyID:      "key",
			SecretAccessKey:  "secret",
			MediaBucket:      "bucket",
			VideoInputBucket: "input",
			Region:           "auto",
		},
		Database: DatabaseConfig{URL: "postgres://db", MaxOpenConns: 1, MaxIdleConns: 1},
		NATS: NATSConfig{
			Servers:           []string{"nats://nats:4222"},
			AuthToken:         "token",
			ProcessingSubject: "vihi.video.lifecycle.events.v1",
			StatusSubject:     "vihi.video.processing.events.v1",
			SubtitleSubject:   "vihi.localization.subtitles.requested.v1",
		},
		Server: ServerConfig{Port: 8002, Host: "0.0.0.0"},
		Service: ServiceConfig{
			MaxVideoSize:     1,
			MaxThumbnailSize: 1,
			DefaultPageSize:  20,
			MaxPageSize:      100,
		},
		Redis:          RedisConfig{Mode: "standalone", Addr: "redis:6379"},
		UserService:    UserServiceConfig{URL: "http://user-service:8001"},
		ContentService: ContentServiceConfig{URL: "http://content-service:8016"},
	}

	if err := cfg.validate(); err != nil {
		t.Fatalf("expected cluster dependencies to validate, got %v", err)
	}
}

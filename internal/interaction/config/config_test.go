package config

import "testing"

func TestValidateRequiresExplicitInteractionDependenciesInCluster(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("USER_SERVICE_URL", "")
	t.Setenv("CONTENT_SERVICE_URL", "")
	t.Setenv("NATS_SUBJECT_EVENTS", "")

	cfg := &Config{
		Database: DatabaseConfig{URL: "postgres://db", MaxOpenConns: 1, MaxIdleConns: 1},
		Redis:    RedisConfig{Mode: "standalone", Addr: "redis:6379"},
		NATS: NATSConfig{
			Servers:       []string{"nats://nats:4222"},
			AuthToken:     "token",
			SubjectEvents: "vihi.interaction.engagement.events.v1",
		},
		Server: ServerConfig{Port: 8003, Host: "0.0.0.0"},
		Service: ServiceConfig{
			MaxCommentLength: 1000,
			DefaultPageSize:  20,
			MaxPageSize:      100,
		},
		UserService:    UserServiceConfig{URL: "http://localhost:8001"},
		ContentService: ContentServiceConfig{URL: "http://localhost:8016"},
	}

	if err := cfg.validate(); err == nil {
		t.Fatal("expected validation error when interaction dependencies are not explicitly configured in Kubernetes")
	}
}

func TestValidateAllowsClusterInteractionDependencies(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("USER_SERVICE_URL", "http://user-service:8001")
	t.Setenv("CONTENT_SERVICE_URL", "http://content-service:8016")
	t.Setenv("NATS_SUBJECT_EVENTS", "vihi.interaction.engagement.events.v1")

	cfg := &Config{
		Database: DatabaseConfig{URL: "postgres://db", MaxOpenConns: 1, MaxIdleConns: 1},
		Redis:    RedisConfig{Mode: "standalone", Addr: "redis:6379"},
		NATS: NATSConfig{
			Servers:       []string{"nats://nats:4222"},
			AuthToken:     "token",
			SubjectEvents: "vihi.interaction.engagement.events.v1",
		},
		Server: ServerConfig{Port: 8003, Host: "0.0.0.0"},
		Service: ServiceConfig{
			MaxCommentLength: 1000,
			DefaultPageSize:  20,
			MaxPageSize:      100,
		},
		UserService:    UserServiceConfig{URL: "http://user-service:8001"},
		ContentService: ContentServiceConfig{URL: "http://content-service:8016"},
	}

	if err := cfg.validate(); err != nil {
		t.Fatalf("expected cluster dependencies to validate, got %v", err)
	}
}

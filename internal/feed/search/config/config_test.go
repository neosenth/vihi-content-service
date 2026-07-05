package config

import (
	"testing"
	"time"
)

// The merged binary runs in the feed pod, which deploys USER_SERVICE_TIMEOUT=10s;
// the search lane must keep its own 5s default under the namespaced env.
func TestLoadUserServiceTimeoutIsNamespaced(t *testing.T) {
	t.Setenv("USER_SERVICE_TIMEOUT", "10s")     // feed pod value must be ignored
	t.Setenv("SEARCH_USER_SERVICE_TIMEOUT", "") // empty = unset for the loader

	cfg, err := Load("http://127.0.0.1:8007")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.UserService.Timeout != 5*time.Second {
		t.Fatalf("expected default 5s search user-service timeout, got %s", cfg.UserService.Timeout)
	}

	t.Setenv("SEARCH_USER_SERVICE_TIMEOUT", "7s")
	cfg, err = Load("http://127.0.0.1:8007")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.UserService.Timeout != 7*time.Second {
		t.Fatalf("expected SEARCH_USER_SERVICE_TIMEOUT override 7s, got %s", cfg.UserService.Timeout)
	}
}

func TestLoadMarksGetPopularSearchesInternal(t *testing.T) {
	cfg, err := Load("http://127.0.0.1:8007")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.Service.InternalEndpoints["/search.v1.SearchService/GetPopularSearches"] {
		t.Fatal("expected GetPopularSearches to be a service-to-service internal endpoint")
	}
	if len(cfg.Service.PublicEndpoints) != 0 {
		t.Fatalf("expected no public endpoints, got %v", cfg.Service.PublicEndpoints)
	}
}

func TestLoadFeedServiceURLDefaultsToSelf(t *testing.T) {
	cfg, err := Load("http://127.0.0.1:8007")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.FeedService.URL != "http://127.0.0.1:8007" {
		t.Fatalf("expected loopback feed URL, got %s", cfg.FeedService.URL)
	}
}

// The interaction domain lives in the same merged binary, so the search
// lane's interaction client must default to self (loopback), not the dead
// standalone http://localhost:8003; the env override is kept for split
// deployments.
func TestLoadInteractionServiceURLDefaultsToSelf(t *testing.T) {
	cfg, err := Load("http://127.0.0.1:8016")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.InteractionService.URL != "http://127.0.0.1:8016" {
		t.Fatalf("expected loopback interaction URL, got %s", cfg.InteractionService.URL)
	}

	t.Setenv("INTERACTION_SERVICE_URL", "http://interaction-service:8003")
	cfg, err = Load("http://127.0.0.1:8016")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.InteractionService.URL != "http://interaction-service:8003" {
		t.Fatalf("expected INTERACTION_SERVICE_URL override, got %s", cfg.InteractionService.URL)
	}
}

func TestValidateRequiresRateLimitPrefixWhenEnabled(t *testing.T) {
	cfg := &Config{}
	cfg.Service.RateLimitEnabled = true
	cfg.Service.RateLimitKeyPrefix = ""
	cfg.Service.SearchRateLimitRPM = 60
	cfg.Service.SearchRateLimitBurst = 20
	cfg.Service.AutocompleteRateLimitRPM = 120
	cfg.Service.AutocompleteRateLimitBurst = 30

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for missing rate-limit key prefix")
	}
}

func TestValidateRejectsInvalidRateLimitBudgets(t *testing.T) {
	cfg := &Config{}
	cfg.Service.RateLimitEnabled = true
	cfg.Service.RateLimitKeyPrefix = "search-service:rate-limit"
	cfg.Service.SearchRateLimitRPM = 0
	cfg.Service.SearchRateLimitBurst = 20
	cfg.Service.AutocompleteRateLimitRPM = 120
	cfg.Service.AutocompleteRateLimitBurst = 30

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for invalid search rate-limit budget")
	}
}

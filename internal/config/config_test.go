package config

import (
	"testing"
	"time"
)

// The merged binary serves public vihi.now link traffic, so its http.Server
// carries the link domain's deployed timeout profile with the link config's
// env names and defaults.
func TestServerTimeoutDefaultsMatchLinkProfile(t *testing.T) {
	t.Setenv("SERVICE_READ_TIMEOUT", "")
	t.Setenv("SERVICE_WRITE_TIMEOUT", "")
	t.Setenv("SERVICE_IDLE_TIMEOUT", "")
	t.Setenv("SERVICE_READ_HEADER_TIMEOUT", "")
	t.Setenv("SERVICE_MAX_HEADER_BYTES", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.ReadTimeout != 10*time.Second {
		t.Fatalf("ReadTimeout: expected 10s, got %v", cfg.Service.ReadTimeout)
	}
	if cfg.Service.WriteTimeout != 15*time.Second {
		t.Fatalf("WriteTimeout: expected 15s, got %v", cfg.Service.WriteTimeout)
	}
	if cfg.Service.IdleTimeout != 60*time.Second {
		t.Fatalf("IdleTimeout: expected 60s, got %v", cfg.Service.IdleTimeout)
	}
	if cfg.Service.ReadHeaderTimeout != 10*time.Second {
		t.Fatalf("ReadHeaderTimeout: expected 10s, got %v", cfg.Service.ReadHeaderTimeout)
	}
	if cfg.Service.MaxHeaderBytes != 1<<20 {
		t.Fatalf("MaxHeaderBytes: expected 1MiB, got %d", cfg.Service.MaxHeaderBytes)
	}
}

func TestServerTimeoutEnvOverrides(t *testing.T) {
	t.Setenv("SERVICE_READ_TIMEOUT", "7s")
	t.Setenv("SERVICE_WRITE_TIMEOUT", "21s")
	t.Setenv("SERVICE_IDLE_TIMEOUT", "90s")
	t.Setenv("SERVICE_READ_HEADER_TIMEOUT", "4s")
	t.Setenv("SERVICE_MAX_HEADER_BYTES", "65536")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.ReadTimeout != 7*time.Second {
		t.Fatalf("ReadTimeout: expected 7s, got %v", cfg.Service.ReadTimeout)
	}
	if cfg.Service.WriteTimeout != 21*time.Second {
		t.Fatalf("WriteTimeout: expected 21s, got %v", cfg.Service.WriteTimeout)
	}
	if cfg.Service.IdleTimeout != 90*time.Second {
		t.Fatalf("IdleTimeout: expected 90s, got %v", cfg.Service.IdleTimeout)
	}
	if cfg.Service.ReadHeaderTimeout != 4*time.Second {
		t.Fatalf("ReadHeaderTimeout: expected 4s, got %v", cfg.Service.ReadHeaderTimeout)
	}
	if cfg.Service.MaxHeaderBytes != 65536 {
		t.Fatalf("MaxHeaderBytes: expected 65536, got %d", cfg.Service.MaxHeaderBytes)
	}
}

func TestMaxHeaderBytesValidation(t *testing.T) {
	t.Setenv("SERVICE_MAX_HEADER_BYTES", "512")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for SERVICE_MAX_HEADER_BYTES < 1024")
	}
}

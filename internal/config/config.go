package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Service             ServiceConfig
	Database            DatabaseConfig
	NATS                NATSConfig
	UserService         UserServiceConfig
	LocalizationService LocalizationServiceConfig
}

type ServiceConfig struct {
	Name              string
	Host              string
	Port              int
	ServiceName       string
	PublicEndpoints   map[string]bool
	InternalEndpoints map[string]bool
	EnableReflection  bool

	// HTTP server hardening. This merged binary serves PUBLIC vihi.now link
	// traffic, so it applies the link domain's deployed timeout profile.
	// Env names and defaults mirror the standalone vihi-link-service config
	// (SERVICE_READ_TIMEOUT etc.), so its deployed values carry over as-is.
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	MaxHeaderBytes    int
}

type DatabaseConfig struct {
	Host            string
	Port            int
	User            string
	Password        string
	Database        string
	SSLMode         string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

type UserServiceConfig struct {
	BaseURL string
	Timeout time.Duration
}

type LocalizationServiceConfig struct {
	BaseURL string
	Timeout time.Duration
}

type NATSConfig struct {
	Servers                   []string
	AuthToken                 string
	SubjectEvents             string
	SubjectUserEvents         string
	SubjectLocalizationUpsert string
	SubjectLocalizationDelete string
}

func Load() (*Config, error) {
	cfg := &Config{
		Service: ServiceConfig{
			Name:        getenv("SERVICE_NAME", "vihi-content-service"),
			Host:        getenv("SERVICE_HOST", "0.0.0.0"),
			Port:        getenvInt("SERVICE_PORT", 8016),
			ServiceName: getenv("SERVICE_NAME", "content-service"),
			PublicEndpoints: map[string]bool{
				"/content.v1.ContentService/GetContent":                       true,
				"/content.v1.ContentService/ListCreatorContent":               true,
				"/content.v1.ContentService/BatchGetNotificationContentViews": true,
			},
			InternalEndpoints: map[string]bool{
				"/content.v1.InternalContentService/UpsertHeroMedia":                     true,
				"/content.v1.InternalContentService/BatchGetContentsByIds":               true,
				"/content.v1.InternalContentService/BatchGetContentsByHeroMediaAssetIds": true,
				"/content.v1.InternalContentService/ListCreatorContentInternal":          true,
				"/content.v1.InternalContentService/SearchContents":                      true,
				"/content.v1.InternalContentService/GetContentsByHashtag":                true,
				"/content.v1.InternalContentService/GetContentsByLocation":               true,
				"/content.v1.InternalContentService/ListRecentTakes":                     true,
				"/content.v1.InternalContentService/SearchHashtags":                      true,
				"/content.v1.InternalContentService/CanArchiveContent":                   true,
				"/content.v1.InternalContentService/ListContentForReview":                true,
				"/content.v1.InternalContentService/GetContentForReview":                 true,
				"/content.v1.InternalContentService/SetContentModerationState":           true,
				"/content.v1.InternalContentService/GetContentStatsForStaff":             true,
			},
			EnableReflection: getenvBool("SERVICE_ENABLE_REFLECTION", true),
			// Defaults match the link domain's standalone deployed profile.
			ReadTimeout:       getenvDuration("SERVICE_READ_TIMEOUT", 10*time.Second),
			WriteTimeout:      getenvDuration("SERVICE_WRITE_TIMEOUT", 15*time.Second),
			IdleTimeout:       getenvDuration("SERVICE_IDLE_TIMEOUT", 60*time.Second),
			ReadHeaderTimeout: getenvDuration("SERVICE_READ_HEADER_TIMEOUT", 10*time.Second),
			MaxHeaderBytes:    getenvInt("SERVICE_MAX_HEADER_BYTES", 1<<20),
		},
		Database: DatabaseConfig{
			Host:            getenv("DB_HOST", "localhost"),
			Port:            getenvInt("DB_PORT", 5432),
			User:            getenv("DB_USER", "vihi"),
			Password:        getenv("DB_PASSWORD", "vihi"),
			Database:        getenv("DB_NAME", "vihi_content_db"),
			SSLMode:         getenv("DB_SSLMODE", "disable"),
			MaxOpenConns:    getenvInt("DB_MAX_OPEN_CONNS", 25),
			MaxIdleConns:    getenvInt("DB_MAX_IDLE_CONNS", 5),
			ConnMaxLifetime: getenvDuration("DB_CONN_MAX_LIFETIME", 5*time.Minute),
		},
		NATS: NATSConfig{
			Servers:                   getenvSlice("NATS_SERVERS", []string{}),
			AuthToken:                 getenv("NATS_AUTH_TOKEN", ""),
			SubjectEvents:             getenv("NATS_SUBJECT_CONTENT_EVENTS", "vihi.content.events.v1"),
			SubjectUserEvents:         getenv("NATS_SUBJECT_USER_EVENTS", "vihi.user.events.v1"),
			SubjectLocalizationUpsert: getenv("NATS_SUBJECT_LOCALIZATION_TEXT_UPSERT", "vihi.localization.text.upserted.v1"),
			SubjectLocalizationDelete: getenv("NATS_SUBJECT_LOCALIZATION_TEXT_DELETE", "vihi.localization.text.deleted.v1"),
		},
		UserService: UserServiceConfig{
			BaseURL: getenv("USER_SERVICE_URL", "http://localhost:8001"),
			Timeout: getenvDuration("USER_SERVICE_TIMEOUT", 5*time.Second),
		},
		LocalizationService: LocalizationServiceConfig{
			BaseURL: getenv("LOCALIZATION_SERVICE_URL", "http://localhost:8021"),
			Timeout: getenvDuration("LOCALIZATION_SERVICE_TIMEOUT", 3*time.Second),
		},
	}
	// Same guard the standalone link config enforced on its server profile.
	if cfg.Service.MaxHeaderBytes < 1024 {
		return nil, fmt.Errorf("SERVICE_MAX_HEADER_BYTES must be >= 1024")
	}
	return cfg, nil
}

func (d DatabaseConfig) DSN() string {
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		d.Host, d.Port, d.User, d.Password, d.Database, d.SSLMode)
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	if value := os.Getenv(key); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}

func getenvBool(key string, fallback bool) bool {
	if value := os.Getenv(key); value != "" {
		switch value {
		case "1", "true", "TRUE", "yes", "YES":
			return true
		case "0", "false", "FALSE", "no", "NO":
			return false
		}
	}
	return fallback
}

func getenvDuration(key string, fallback time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil {
			return parsed
		}
	}
	return fallback
}

func getenvSlice(key string, fallback []string) []string {
	if value := os.Getenv(key); value != "" {
		parts := strings.Split(value, ",")
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return fallback
}

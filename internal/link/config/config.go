package config

import (
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config holds all service configuration.
type Config struct {
	Service      ServiceConfig
	Database     DatabaseConfig
	Redis        RedisConfig
	NATS         NATSConfig
	Dependencies DependenciesConfig
	Share        ShareConfig
	Media        MediaConfig
	AppLinks     AppLinksConfig
}

type ServiceConfig struct {
	Name              string
	Host              string
	Port              int
	LogLevel          string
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
	Name            string
	SSLMode         string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

type RedisConfig struct {
	Mode             string
	Addr             string
	MasterName       string
	SentinelAddrs    []string
	Password         string
	SentinelPassword string
	DB               int
	PoolSize         int
	MinIdleConns     int
	KeyPrefix        string
}

type NATSConfig struct {
	Servers              []string
	AuthToken            string
	Durable              string
	SubjectEvents        string
	SubjectContentEvents string
	SubjectUserEvents    string
}

type DependenciesConfig struct {
	FeedServiceURL              string
	FeedServiceTimeout          time.Duration
	FeedCircuitFailureThreshold int
	FeedCircuitCooldown         time.Duration
	UserServiceURL              string
	UserServiceTimeout          time.Duration
	ShareCreateAuthEnabled      bool
}

type ShareConfig struct {
	BaseURL                 string
	HomepageRedirectURL     string
	ShortCodeLen            int
	RateLimitCreatePerMin   int
	RateLimitRedirectPerMin int
	RateLimitPreviewPerMin  int
	MaxCreateBodyBytes      int64
	ValidateContentTimeout  time.Duration
	PreviewCacheTTL         time.Duration
	PreviewCacheStaleTTL    time.Duration
}

type MediaConfig struct {
	CDNDomain  string
	AuthSecret string
}

type AppLinksConfig struct {
	AndroidPackageName        string
	AndroidSHA256Fingerprints []string
	AppleTeamID               string
	AppleBundleID             string
	OpenAppDeepLinkTemplate   string
	AndroidPlayStoreURL       string
	AppleAppStoreURL          string
}

// Load loads configuration from environment.
func Load() (*Config, error) {
	if err := loadEnv(); err != nil {
		log.Println("No .env file found, using environment variables")
	}
	cfg := &Config{
		Service: ServiceConfig{
			Name:              getEnv("SERVICE_NAME", "vihi-link-service"),
			Host:              getEnv("SERVICE_HOST", "0.0.0.0"),
			Port:              getEnvInt("SERVICE_PORT", 8010),
			LogLevel:          getEnv("LOG_LEVEL", "info"),
			ReadTimeout:       getEnvDuration("SERVICE_READ_TIMEOUT", 10*time.Second),
			WriteTimeout:      getEnvDuration("SERVICE_WRITE_TIMEOUT", 15*time.Second),
			IdleTimeout:       getEnvDuration("SERVICE_IDLE_TIMEOUT", 60*time.Second),
			ReadHeaderTimeout: getEnvDuration("SERVICE_READ_HEADER_TIMEOUT", 10*time.Second),
			MaxHeaderBytes:    getEnvInt("SERVICE_MAX_HEADER_BYTES", 1<<20),
		},
		// Inside the merged content-service binary the link domain keeps its
		// OWN database (vihi_share_link_db) and reads LINK_DB_* exclusively so
		// it cannot collide with the content domain's DB_* configuration.
		Database: DatabaseConfig{
			Host:            getEnv("LINK_DB_HOST", "localhost"),
			Port:            getEnvInt("LINK_DB_PORT", 5432),
			User:            getEnv("LINK_DB_USER", ""),
			Password:        getEnv("LINK_DB_PASSWORD", ""),
			Name:            getEnv("LINK_DB_NAME", "vihi_share_link_db"),
			SSLMode:         getEnv("LINK_DB_SSLMODE", "require"),
			MaxOpenConns:    getEnvInt("LINK_DB_MAX_OPEN_CONNS", 20),
			MaxIdleConns:    getEnvInt("LINK_DB_MAX_IDLE_CONNS", 2),
			ConnMaxLifetime: getEnvDuration("LINK_DB_CONN_MAX_LIFETIME", 30*time.Minute),
			ConnMaxIdleTime: getEnvDuration("LINK_DB_CONN_MAX_IDLE_TIME", 10*time.Minute),
		},
		Redis: RedisConfig{
			Mode:             getEnv("REDIS_MODE", "standalone"),
			Addr:             getEnv("REDIS_ADDR", ""),
			MasterName:       getEnv("REDIS_MASTER_NAME", "mymaster"),
			SentinelAddrs:    getEnvSlice("REDIS_SENTINEL_ADDRS", []string{}),
			Password:         getEnv("REDIS_PASSWORD", ""),
			SentinelPassword: getEnv("REDIS_SENTINEL_PASSWORD", ""),
			// LINK_REDIS_DB selects the link domain's logical Redis DB. It
			// intentionally does NOT fall back to the shared REDIS_DB (the
			// domains had divergent standalone defaults, so a shared value
			// would silently move keyspaces); the default matches the
			// standalone link-service default (0).
			DB:           getEnvInt("LINK_REDIS_DB", 0),
			PoolSize:     getEnvInt("REDIS_POOL_SIZE", 10),
			MinIdleConns: getEnvInt("REDIS_MIN_IDLE_CONNS", 2),
			// LINK_REDIS_KEY_PREFIX keeps the link domain's cache namespace
			// distinct from the other domains sharing this process; the
			// default matches the standalone deployment's configured prefix.
			KeyPrefix: getEnv("LINK_REDIS_KEY_PREFIX", "link-service"),
		},
		NATS: NATSConfig{
			Servers:   getEnvSlice("NATS_SERVERS", []string{}),
			AuthToken: getEnv("NATS_AUTH_TOKEN", ""),
			// LINK_NATS_DURABLE is the durable-name base the cache
			// invalidators derive from; it MUST stay "link-service" so the
			// derived durables keep their exact standalone names
			// (link-service-content-cache-invalidator /
			// link-service-user-cache-invalidator).
			Durable: getEnv("LINK_NATS_DURABLE", "link-service"),
			// NATS_SUBJECT_SHARE_EVENTS replaces the standalone service's
			// NATS_SUBJECT_EVENTS: the interaction domain in this merged
			// binary already reads NATS_SUBJECT_EVENTS for a different
			// subject, so the link domain gets a share-specific key.
			SubjectEvents:        getEnv("NATS_SUBJECT_SHARE_EVENTS", "vihi.share.events.v1"),
			SubjectContentEvents: getEnv("NATS_SUBJECT_CONTENT_EVENTS", "vihi.content.events.v1"),
			SubjectUserEvents:    getEnv("NATS_SUBJECT_USER_EVENTS", "vihi.user.events.v1"),
		},
		Dependencies: DependenciesConfig{
			// The feed domain now lives in the same process; when
			// FEED_SERVICE_URL is not set explicitly, default to self (this
			// binary's own listen port). The env override remains for split
			// deployments.
			FeedServiceURL:              getEnv("FEED_SERVICE_URL", selfFeedServiceURL()),
			FeedServiceTimeout:          getEnvDuration("FEED_SERVICE_TIMEOUT", 12*time.Second),
			FeedCircuitFailureThreshold: getEnvInt("FEED_SERVICE_CB_FAILURE_THRESHOLD", 5),
			FeedCircuitCooldown:         getEnvDuration("FEED_SERVICE_CB_COOLDOWN", 20*time.Second),
			UserServiceURL:              getEnv("USER_SERVICE_URL", "http://localhost:8001"),
			UserServiceTimeout:          getEnvDuration("USER_SERVICE_TIMEOUT", 5*time.Second),
			ShareCreateAuthEnabled:      getEnvBool("SHARE_CREATE_AUTH_ENABLED", true),
		},
		Share: ShareConfig{
			BaseURL:                 getEnv("SHARE_BASE_URL", "https://vihi.now"),
			HomepageRedirectURL:     getEnv("SHARE_HOMEPAGE_REDIRECT_URL", "https://vihi.now"),
			ShortCodeLen:            getEnvInt("SHARE_SHORT_CODE_LEN", 10),
			RateLimitCreatePerMin:   getEnvInt("SHARE_RATE_LIMIT_CREATE_PER_MIN", 10),
			RateLimitRedirectPerMin: getEnvInt("SHARE_RATE_LIMIT_REDIRECT_PER_MIN", 60),
			RateLimitPreviewPerMin:  getEnvInt("SHARE_RATE_LIMIT_PREVIEW_PER_MIN", 30),
			MaxCreateBodyBytes:      getEnvInt64("SHARE_MAX_CREATE_BODY_BYTES", 1048576),
			ValidateContentTimeout:  getEnvDuration("SHARE_VALIDATE_CONTENT_TIMEOUT", 8*time.Second),
			PreviewCacheTTL:         getEnvDuration("SHARE_PREVIEW_CACHE_TTL", 5*time.Minute),
			PreviewCacheStaleTTL:    getEnvDuration("SHARE_PREVIEW_CACHE_STALE_TTL", 30*time.Minute),
		},
		Media: MediaConfig{
			CDNDomain:  getEnv("MEDIA_CDN_DOMAIN", ""),
			AuthSecret: getEnv("MEDIA_CDN_AUTH_SECRET", ""),
		},
		AppLinks: AppLinksConfig{
			AndroidPackageName:        getEnv("ANDROID_PACKAGE_NAME", ""),
			AndroidSHA256Fingerprints: getEnvSlice("ANDROID_SHA256_FINGERPRINTS", []string{}),
			AppleTeamID:               getEnv("APPLE_TEAM_ID", ""),
			AppleBundleID:             getEnv("APPLE_BUNDLE_ID", ""),
			OpenAppDeepLinkTemplate:   getEnv("OPEN_APP_DEEPLINK_TEMPLATE", "vihi://vihi.now/v/%s"),
			AndroidPlayStoreURL:       getEnv("ANDROID_PLAY_STORE_URL", ""),
			AppleAppStoreURL:          getEnv("APPLE_APP_STORE_URL", ""),
		},
	}

	if cfg.Share.ShortCodeLen < 8 {
		cfg.Share.ShortCodeLen = 8
	}
	if cfg.Share.ShortCodeLen > 24 {
		cfg.Share.ShortCodeLen = 24
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	if c.Service.Port < 1 || c.Service.Port > 65535 {
		return fmt.Errorf("SERVICE_PORT must be 1-65535")
	}
	if c.Database.User == "" || c.Database.Password == "" {
		return fmt.Errorf("LINK_DB_USER and LINK_DB_PASSWORD are required")
	}
	if err := mustBeValidURL("SHARE_BASE_URL", c.Share.BaseURL, false); err != nil {
		return err
	}
	if err := validateRequiredSetting("NATS_SUBJECT_SHARE_EVENTS", c.NATS.SubjectEvents); err != nil {
		return err
	}
	if err := validateRequiredSetting("NATS_SUBJECT_CONTENT_EVENTS", c.NATS.SubjectContentEvents); err != nil {
		return err
	}
	if err := validateRequiredSetting("LINK_NATS_DURABLE", c.NATS.Durable); err != nil {
		return err
	}
	if c.Share.HomepageRedirectURL != "" {
		if err := mustBeValidURL("SHARE_HOMEPAGE_REDIRECT_URL", c.Share.HomepageRedirectURL, false); err != nil {
			return err
		}
	}
	// FEED_SERVICE_URL: when unset it defaults to this process itself
	// (loopback), which is always valid; only validate explicit overrides.
	if explicit, set := os.LookupEnv("FEED_SERVICE_URL"); set && strings.TrimSpace(explicit) != "" {
		if err := validateUpstreamServiceURL("FEED_SERVICE_URL", c.Dependencies.FeedServiceURL); err != nil {
			return err
		}
	} else if strings.TrimSpace(c.Dependencies.FeedServiceURL) == "" {
		return fmt.Errorf("FEED_SERVICE_URL is required")
	}
	if c.Dependencies.ShareCreateAuthEnabled {
		if err := validateUpstreamServiceURL("USER_SERVICE_URL", c.Dependencies.UserServiceURL); err != nil {
			return err
		}
	}
	if strings.TrimSpace(c.AppLinks.AndroidPlayStoreURL) != "" {
		if err := mustBeValidURL("ANDROID_PLAY_STORE_URL", c.AppLinks.AndroidPlayStoreURL, false); err != nil {
			return err
		}
	}
	if strings.TrimSpace(c.AppLinks.AppleAppStoreURL) != "" {
		if err := mustBeValidURL("APPLE_APP_STORE_URL", c.AppLinks.AppleAppStoreURL, false); err != nil {
			return err
		}
	}
	if c.Share.MaxCreateBodyBytes < 1024 {
		return fmt.Errorf("SHARE_MAX_CREATE_BODY_BYTES must be >= 1024")
	}
	if c.Service.MaxHeaderBytes < 1024 {
		return fmt.Errorf("SERVICE_MAX_HEADER_BYTES must be >= 1024")
	}
	if c.Share.PreviewCacheTTL <= 0 || c.Share.PreviewCacheStaleTTL < c.Share.PreviewCacheTTL {
		return fmt.Errorf("preview cache TTLs are invalid")
	}
	if c.Dependencies.FeedCircuitFailureThreshold < 1 {
		return fmt.Errorf("FEED_SERVICE_CB_FAILURE_THRESHOLD must be >= 1")
	}
	if c.Redis.Mode == "sentinel" {
		if len(c.Redis.SentinelAddrs) == 0 {
			return fmt.Errorf("REDIS_SENTINEL_ADDRS is required for sentinel mode")
		}
		if c.Redis.MasterName == "" {
			return fmt.Errorf("REDIS_MASTER_NAME is required for sentinel mode")
		}
	}
	return nil
}

func loadEnv() error {
	return godotenv.Load()
}

// selfFeedServiceURL points the link domain's share-preview feed client at
// the feed handlers served by this same process (same pod).
func selfFeedServiceURL() string {
	return fmt.Sprintf("http://127.0.0.1:%s", getEnv("SERVICE_PORT", "8016"))
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func getEnvInt(key string, defaultVal int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return defaultVal
}

func getEnvInt64(key string, defaultVal int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return defaultVal
}

func getEnvBool(key string, defaultVal bool) bool {
	if v := strings.TrimSpace(strings.ToLower(os.Getenv(key))); v != "" {
		switch v {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return defaultVal
}

func getEnvDuration(key string, defaultVal time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return defaultVal
}

func getEnvSlice(key string, defaultVal []string) []string {
	v := os.Getenv(key)
	if v == "" {
		return defaultVal
	}
	var out []string
	for _, s := range strings.Split(v, ",") {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (d DatabaseConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		d.Host, d.Port, d.User, d.Password, d.Name, d.SSLMode,
	)
}

func mustBeValidURL(name, raw string, requireHTTPS bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("%s must be a valid absolute URL", name)
	}
	if requireHTTPS && u.Scheme != "https" {
		return fmt.Errorf("%s must use https", name)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%s must use http or https", name)
	}
	return nil
}

func validateRequiredSetting(envKey, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", envKey)
	}
	if _, inCluster := os.LookupEnv("KUBERNETES_SERVICE_HOST"); inCluster {
		if explicit, set := os.LookupEnv(envKey); !set || strings.TrimSpace(explicit) == "" {
			return fmt.Errorf("%s must be explicitly set when running in Kubernetes", envKey)
		}
	}
	return nil
}

func validateUpstreamServiceURL(envKey, raw string) error {
	if err := validateRequiredSetting(envKey, raw); err != nil {
		return err
	}
	if err := mustBeValidURL(envKey, raw, false); err != nil {
		return err
	}
	parsed, _ := url.Parse(strings.TrimSpace(raw))
	if _, inCluster := os.LookupEnv("KUBERNETES_SERVICE_HOST"); inCluster && parsed != nil && isLoopbackHost(parsed.Hostname()) {
		return fmt.Errorf("%s cannot use a loopback host when running in Kubernetes", envKey)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(trimmed, "localhost") {
		return true
	}
	ip := net.ParseIP(trimmed)
	return ip != nil && ip.IsLoopback()
}

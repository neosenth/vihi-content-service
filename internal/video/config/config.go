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

// Config holds the application configuration
type Config struct {
	Server         ServerConfig
	Database       DatabaseConfig
	Redis          RedisConfig
	S3             S3Config
	NATS           NATSConfig
	Service        ServiceConfig
	UserService    UserServiceConfig
	ContentService ContentServiceConfig
}

// ServerConfig holds server-related configuration
type ServerConfig struct {
	Port             int
	Host             string
	ReadTimeout      time.Duration
	WriteTimeout     time.Duration
	ShutdownTimeout  time.Duration
	EnableReflection bool
}

// DatabaseConfig holds database-related configuration
type DatabaseConfig struct {
	URL             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

// RedisConfig holds Redis-related configuration
type RedisConfig struct {
	Addr             string
	Mode             string
	MasterName       string
	SentinelAddrs    []string
	Password         string
	SentinelPassword string
	DB               int
	KeyPrefix        string
}

// S3Config holds S3-related configuration
type S3Config struct {
	Endpoint         string
	Region           string
	AccessKeyID      string
	SecretAccessKey  string
	MediaBucket      string // Bucket for processed media (HLS, thumbnails, sounds)
	VideoInputBucket string // Bucket for source video uploads (triggers processing pipeline)
	UsePathStyle     bool
	UploadExpiry     time.Duration
	MultipartSize    int64
}

// NATSConfig holds NATS-related configuration
type NATSConfig struct {
	Servers           []string
	AuthToken         string
	ProcessingSubject string
	StatusSubject     string
	SubtitleSubject   string
	UserEventSubject  string
	WriteTimeout      time.Duration
	RequiredAcks      int
}

// ServiceConfig holds service-specific configuration
type ServiceConfig struct {
	MaxVideoSize      int64
	MaxThumbnailSize  int64
	DefaultPageSize   int
	MaxPageSize       int
	TrendingSoundsMin int64
	ServiceName       string          // Name of this service
	InternalEndpoints map[string]bool // Service-to-service only RPCs
	MediaAuthSecret   string          // Secret for signing media tokens
	MediaCDNDomain    string          // Domain for media CDN (e.g. media.vihi.now)
	MediaCookieDomain string          // Cookie domain for cross-subdomain (e.g. .vihi.now)
}

// UserServiceConfig holds User Service client configuration
type UserServiceConfig struct {
	URL      string
	Timeout  time.Duration
	CacheTTL time.Duration
}

type ContentServiceConfig struct {
	URL     string
	Timeout time.Duration
}

// deriveMediaCookieDomain derives the cookie domain from MEDIA_CDN_DOMAIN for cross-subdomain auth.
// e.g. media.vihi.now -> .vihi.now, media.vihi.now -> .vihi.now
func deriveMediaCookieDomain(cdnDomain string) string {
	cdnDomain = strings.TrimSpace(cdnDomain)
	cdnDomain = strings.TrimPrefix(cdnDomain, "https://")
	cdnDomain = strings.TrimPrefix(cdnDomain, "http://")
	cdnDomain = strings.Split(cdnDomain, "/")[0] // strip path if any
	parts := strings.Split(cdnDomain, ".")
	if len(parts) >= 2 {
		return "." + strings.Join(parts[1:], ".")
	}
	return ".vihi.now" // fallback when CDN domain is empty or invalid
}

// Load loads configuration from environment variables
func Load() (*Config, error) {
	// Load .env file if it exists (like user-service and gateway)
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on environment variables")
	}

	cfg := &Config{
		Server: ServerConfig{
			Port:             getEnvInt("SERVER_PORT", 8002),
			Host:             getEnv("SERVER_HOST", "0.0.0.0"),
			ReadTimeout:      getEnvDuration("SERVER_READ_TIMEOUT", 30*time.Second),
			WriteTimeout:     getEnvDuration("SERVER_WRITE_TIMEOUT", 30*time.Second),
			ShutdownTimeout:  getEnvDuration("SERVER_SHUTDOWN_TIMEOUT", 15*time.Second),
			EnableReflection: getEnvBool("SERVER_ENABLE_REFLECTION", true),
		},
		Database: DatabaseConfig{
			URL:             getDatabaseURL(),
			MaxOpenConns:    getEnvInt("VIDEO_DB_MAX_OPEN_CONNS", 25),
			MaxIdleConns:    getEnvInt("VIDEO_DB_MAX_IDLE_CONNS", 25),
			ConnMaxLifetime: getEnvDuration("VIDEO_DB_CONN_MAX_LIFETIME", 5*time.Minute),
		},
		Redis: RedisConfig{
			Addr:             getEnv("REDIS_ADDR", "localhost:6379"),
			Mode:             getEnv("REDIS_MODE", "standalone"),
			MasterName:       getEnv("REDIS_MASTER_NAME", "mymaster"),
			SentinelAddrs:    getEnvSlice("REDIS_SENTINEL_ADDRS", nil),
			Password:         getEnv("REDIS_PASSWORD", ""),
			SentinelPassword: getEnv("REDIS_SENTINEL_PASSWORD", ""),
			// VIDEO_REDIS_DB selects the video domain's logical Redis DB. It
			// intentionally does NOT fall back to the shared REDIS_DB (the
			// domains had divergent standalone defaults, so a shared value
			// would silently move keyspaces); the default matches the
			// standalone video-service default (0).
			DB: getEnvInt("VIDEO_REDIS_DB", 0),
			// VIDEO_REDIS_KEY_PREFIX keeps the video domain's cache namespace
			// distinct inside the merged binary. It intentionally does NOT
			// fall back to the shared REDIS_KEY_PREFIX (which the content
			// domain owns); the default matches the standalone deployment.
			KeyPrefix: getEnv("VIDEO_REDIS_KEY_PREFIX", "video-service"),
		},
		S3: S3Config{
			Endpoint:         getEnv("S3_ENDPOINT", ""),
			Region:           getEnv("S3_REGION", "us-east-1"),
			AccessKeyID:      getEnv("S3_ACCESS_KEY_ID", ""),
			SecretAccessKey:  getEnv("S3_SECRET_ACCESS_KEY", ""),
			MediaBucket:      getEnv("S3_MEDIA_BUCKET", "vihi-media"),
			VideoInputBucket: getEnv("S3_VIDEO_INPUT_BUCKET", getEnv("S3_MEDIA_BUCKET", "vihi-media")),
			UsePathStyle:     getEnvBool("S3_USE_PATH_STYLE", false),
			UploadExpiry:     getEnvDuration("S3_UPLOAD_EXPIRY", 15*time.Minute),
			MultipartSize:    getEnvInt64("S3_MULTIPART_SIZE", 100*1024*1024),
		},
		NATS: NATSConfig{
			Servers:           getEnvSlice("NATS_SERVERS", []string{"nats://localhost:4222"}),
			AuthToken:         getEnv("NATS_AUTH_TOKEN", ""),
			ProcessingSubject: getEnv("NATS_SUBJECT_PROCESSING", "vihi.video.lifecycle.events.v1"),
			StatusSubject:     getEnv("NATS_SUBJECT_STATUS", "vihi.video.processing.events.v1"),
			SubtitleSubject:   getEnv("NATS_SUBJECT_SUBTITLE_REQUESTS", "vihi.localization.subtitles.requested.v1"),
			UserEventSubject:  getEnv("NATS_SUBJECT_USER_EVENTS", "vihi.user.events.v1"),
			WriteTimeout:      getEnvDuration("NATS_PUBLISH_TIMEOUT", 10*time.Second),
			RequiredAcks:      getEnvInt("NATS_REQUIRED_ACKS", -1),
		},
		Service: ServiceConfig{
			MaxVideoSize:      getEnvInt64("MAX_VIDEO_SIZE", 500*1024*1024),
			MaxThumbnailSize:  getEnvInt64("MAX_THUMBNAIL_SIZE", 5*1024*1024),
			DefaultPageSize:   getEnvInt("DEFAULT_PAGE_SIZE", 20),
			MaxPageSize:       getEnvInt("MAX_PAGE_SIZE", 100),
			TrendingSoundsMin: getEnvInt64("TRENDING_SOUNDS_MIN", 10),
			// VIDEO_SERVICE_NAME is the domain's outbound X-Service-Name
			// identity. It intentionally does NOT fall back to the shared
			// SERVICE_NAME (which the merged binary sets to content-service):
			// downstream internal-endpoint allowlists expect "video-service".
			ServiceName:       getEnv("VIDEO_SERVICE_NAME", "video-service"),
			InternalEndpoints: defaultInternalEndpoints(),
			MediaAuthSecret:   getEnv("MEDIA_CDN_AUTH_SECRET", ""),
			MediaCDNDomain:    getEnv("MEDIA_CDN_DOMAIN", ""),
			MediaCookieDomain: deriveMediaCookieDomain(getEnv("MEDIA_CDN_DOMAIN", "")),
		},
		UserService: UserServiceConfig{
			URL:      getEnv("USER_SERVICE_URL", ""),
			Timeout:  getEnvDuration("USER_SERVICE_TIMEOUT", 5*time.Second),
			CacheTTL: getEnvDuration("USER_SERVICE_CACHE_TTL", 5*time.Minute),
		},
		ContentService: ContentServiceConfig{
			// The content domain now lives in the same process; when
			// CONTENT_SERVICE_URL is not set explicitly, default to self
			// (this binary's own listen port).
			URL:     getEnv("CONTENT_SERVICE_URL", selfContentServiceURL()),
			Timeout: getEnvDuration("CONTENT_SERVICE_TIMEOUT", 5*time.Second),
		},
	}

	// Validate required configuration
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func defaultInternalEndpoints() map[string]bool {
	return map[string]bool{
		"/video.v1.InternalVideoService/UpdateVideoStatus":    true,
		"/video.v1.InternalVideoService/AddVideoFile":         true,
		"/video.v1.InternalVideoService/BatchAddVideoFiles":   true,
		"/video.v1.InternalVideoService/RegisterCaptionTrack": true,
	}
}

// validate checks that required configuration values are set
func (c *Config) validate() error {
	// S3 Configuration
	if c.S3.AccessKeyID == "" {
		return fmt.Errorf("S3_ACCESS_KEY_ID is required")
	}
	if c.S3.SecretAccessKey == "" {
		return fmt.Errorf("S3_SECRET_ACCESS_KEY is required")
	}
	if c.S3.MediaBucket == "" {
		return fmt.Errorf("S3_MEDIA_BUCKET is required")
	}
	if c.S3.VideoInputBucket == "" {
		return fmt.Errorf("S3_VIDEO_INPUT_BUCKET is required")
	}
	if c.S3.Region == "" {
		return fmt.Errorf("S3_REGION is required")
	}

	// Database Configuration
	if c.Database.URL == "" {
		return fmt.Errorf("VIDEO_DATABASE_URL is required")
	}
	if c.Database.MaxOpenConns <= 0 {
		return fmt.Errorf("VIDEO_DB_MAX_OPEN_CONNS must be positive")
	}
	if c.Database.MaxIdleConns <= 0 {
		return fmt.Errorf("VIDEO_DB_MAX_IDLE_CONNS must be positive")
	}

	// NATS Configuration
	if len(c.NATS.Servers) == 0 {
		return fmt.Errorf("NATS_SERVERS is required")
	}
	if c.NATS.AuthToken == "" {
		return fmt.Errorf("NATS_AUTH_TOKEN is required")
	}
	if c.NATS.ProcessingSubject == "" {
		return fmt.Errorf("NATS_SUBJECT_PROCESSING is required")
	}
	if c.NATS.StatusSubject == "" {
		return fmt.Errorf("NATS_SUBJECT_STATUS is required")
	}
	if c.NATS.SubtitleSubject == "" {
		return fmt.Errorf("NATS_SUBJECT_SUBTITLE_REQUESTS is required")
	}
	if err := validateRequiredSetting("NATS_SUBJECT_PROCESSING", c.NATS.ProcessingSubject); err != nil {
		return err
	}
	if err := validateRequiredSetting("NATS_SUBJECT_STATUS", c.NATS.StatusSubject); err != nil {
		return err
	}
	if err := validateRequiredSetting("NATS_SUBJECT_SUBTITLE_REQUESTS", c.NATS.SubtitleSubject); err != nil {
		return err
	}

	// Server Configuration
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("SERVER_PORT must be between 1-65535, got %d", c.Server.Port)
	}
	if c.Server.Host == "" {
		return fmt.Errorf("SERVER_HOST is required")
	}

	// Service Configuration
	if c.Service.MaxVideoSize <= 0 {
		return fmt.Errorf("MAX_VIDEO_SIZE must be positive")
	}
	if c.Service.MaxThumbnailSize <= 0 {
		return fmt.Errorf("MAX_THUMBNAIL_SIZE must be positive")
	}
	if c.Service.DefaultPageSize <= 0 {
		return fmt.Errorf("DEFAULT_PAGE_SIZE must be positive")
	}
	if c.Service.MaxPageSize <= 0 {
		return fmt.Errorf("MAX_PAGE_SIZE must be positive")
	}
	if c.Service.MaxPageSize < c.Service.DefaultPageSize {
		return fmt.Errorf("MAX_PAGE_SIZE must be >= DEFAULT_PAGE_SIZE")
	}

	// Redis Configuration
	if c.Redis.Mode == "sentinel" && len(c.Redis.SentinelAddrs) == 0 {
		return fmt.Errorf("REDIS_SENTINEL_ADDRS is required when REDIS_MODE=sentinel")
	}
	if c.Redis.Mode != "sentinel" && c.Redis.Addr == "" {
		return fmt.Errorf("REDIS_ADDR is required")
	}

	// User Service Configuration
	if err := validateUpstreamServiceURL("USER_SERVICE_URL", c.UserService.URL); err != nil {
		return err
	}
	// CONTENT_SERVICE_URL: when unset it defaults to this process itself
	// (loopback), which is always valid; only validate explicit overrides.
	if explicit, set := os.LookupEnv("CONTENT_SERVICE_URL"); set && strings.TrimSpace(explicit) != "" {
		if err := validateUpstreamServiceURL("CONTENT_SERVICE_URL", c.ContentService.URL); err != nil {
			return err
		}
	} else if strings.TrimSpace(c.ContentService.URL) == "" {
		return fmt.Errorf("CONTENT_SERVICE_URL is required")
	}

	return nil
}

// selfContentServiceURL points the absorbed video domain's content client at
// the content handlers served by this same process.
func selfContentServiceURL() string {
	return fmt.Sprintf("http://127.0.0.1:%s", getEnv("SERVICE_PORT", "8016"))
}

// GetDatabaseURL returns the PostgreSQL connection string
func (c *Config) GetDatabaseURL() string {
	return c.Database.URL
}

// GetRedisAddr returns the Redis address
func (c *Config) GetRedisAddr() string {
	return c.Redis.Addr
}

// getDatabaseURL builds the connection string for the video domain's OWN
// database (vihi_video_db). The merged content-service binary keeps the
// content database on the plain DB_* variables, so the absorbed video domain
// reads VIDEO_DB_* / VIDEO_DATABASE_URL exclusively.
func getDatabaseURL() string {
	if url := os.Getenv("VIDEO_DATABASE_URL"); url != "" {
		return url
	}
	host := getEnv("VIDEO_DB_HOST", "localhost")
	port := getEnv("VIDEO_DB_PORT", "5432")
	user := getEnv("VIDEO_DB_USER", "vihi")
	password := getEnv("VIDEO_DB_PASSWORD", "vihi123")
	name := getEnv("VIDEO_DB_NAME", "vihi_video_db")
	sslmode := getEnv("VIDEO_DB_SSLMODE", "disable")

	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
		user, password, host, port, name, sslmode)
}

// GetServerAddr returns the server address
func (c *Config) GetServerAddr() string {
	return fmt.Sprintf("%s:%d", c.Server.Host, c.Server.Port)
}

// Helper functions

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.Atoi(value); err == nil {
			return intVal
		}
	}
	return defaultValue
}

func getEnvInt64(key string, defaultValue int64) int64 {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.ParseInt(value, 10, 64); err == nil {
			return intVal
		}
	}
	return defaultValue
}

func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		if boolVal, err := strconv.ParseBool(value); err == nil {
			return boolVal
		}
	}
	return defaultValue
}

func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if duration, err := time.ParseDuration(value); err == nil {
			return duration
		}
	}
	return defaultValue
}

func getEnvSlice(key string, defaultValue []string) []string {
	if value := os.Getenv(key); value != "" {
		return strings.Split(value, ",")
	}
	return defaultValue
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
	parsed, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%s must be a valid URL: %w", envKey, err)
	}
	if _, inCluster := os.LookupEnv("KUBERNETES_SERVICE_HOST"); inCluster && isLoopbackHost(parsed.Hostname()) {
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

package client

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

// UserClient handles communication with the User Service (internal GetUser only)
type UserClient struct {
	client      userv1connect.InternalUserServiceClient
	cache       *userCache
	serviceName string // Name of this service for service-to-service calls
}

// userCache provides in-memory caching for user summaries
type userCache struct {
	mu      sync.RWMutex
	entries map[uuid.UUID]*cachedUser
	ttl     time.Duration
}

type cachedUser struct {
	summary   *models.UserSummary
	expiresAt time.Time
}

// UserClientConfig holds configuration for the user client
type UserClientConfig struct {
	BaseURL      string
	Timeout      time.Duration
	CacheTTL     time.Duration
	MaxCacheSize int
	ServiceName  string // Name of this service
}

// NewUserClient creates a new User Service client
func NewUserClient(cfg UserClientConfig) *UserClient {
	httpClient := &http.Client{
		Timeout: cfg.Timeout,
	}

	client := userv1connect.NewInternalUserServiceClient(
		httpClient,
		cfg.BaseURL,
		connect.WithGRPC(),
	)

	cacheTTL := cfg.CacheTTL
	if cacheTTL == 0 {
		cacheTTL = 5 * time.Minute
	}

	return &UserClient{
		client:      client,
		serviceName: cfg.ServiceName,
		cache: &userCache{
			entries: make(map[uuid.UUID]*cachedUser),
			ttl:     cacheTTL,
		},
	}
}

// GetUserSummary fetches a user summary by ID (with caching)
func (c *UserClient) GetUserSummary(ctx context.Context, userID uuid.UUID) (*models.UserSummary, error) {
	// Check cache first
	if summary := c.cache.get(userID); summary != nil {
		return summary, nil
	}

	// Fetch from Internal User Service (service-to-service only)
	req := connect.NewRequest(&userv1.GetUserRequest{
		Id: userID.String(),
	})

	// Add service header for internal endpoint access
	req.Header().Set("X-Service-Name", c.serviceName)

	resp, err := c.client.GetUser(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}

	if resp.Msg.User == nil {
		return nil, nil
	}

	// Convert to UserSummary (User has same field names as PublicUser)
	summary := &models.UserSummary{
		ID:        userID,
		Username:  resp.Msg.User.Username,
		AvatarURL: resp.Msg.User.AvatarUrl,
	}

	// Cache the result
	c.cache.set(userID, summary)

	return summary, nil
}

// GetUserSummaries fetches multiple user summaries by IDs (with caching)
func (c *UserClient) GetUserSummaries(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.UserSummary, error) {
	result := make(map[uuid.UUID]*models.UserSummary)
	var toFetch []uuid.UUID

	// Check cache for each user
	for _, userID := range userIDs {
		if summary := c.cache.get(userID); summary != nil {
			result[userID] = summary
		} else {
			toFetch = append(toFetch, userID)
		}
	}

	// Fetch missing users from User Service
	// Note: This could be optimized with a batch RPC if User Service supports it
	for _, userID := range toFetch {
		summary, err := c.GetUserSummary(ctx, userID)
		if err != nil {
			// Log error but continue - don't fail the whole request
			fmt.Printf("Warning: failed to fetch user %s: %v\n", userID, err)
			continue
		}
		if summary != nil {
			result[userID] = summary
		}
	}

	return result, nil
}

// cache methods

func (c *userCache) get(userID uuid.UUID) *models.UserSummary {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, ok := c.entries[userID]
	if !ok {
		return nil
	}

	if time.Now().After(entry.expiresAt) {
		return nil
	}

	return entry.summary
}

func (c *userCache) set(userID uuid.UUID, summary *models.UserSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.entries[userID] = &cachedUser{
		summary:   summary,
		expiresAt: time.Now().Add(c.ttl),
	}

	// Simple cache eviction: remove expired entries periodically
	// In production, use a proper LRU cache like github.com/hashicorp/golang-lru
	if len(c.entries) > 10000 {
		c.evictExpired()
	}
}

func (c *userCache) evictExpired() {
	now := time.Now()
	for id, entry := range c.entries {
		if now.After(entry.expiresAt) {
			delete(c.entries, id)
		}
	}
}

// InvalidateUser removes a user from the cache
func (c *UserClient) InvalidateUser(userID uuid.UUID) {
	c.cache.mu.Lock()
	defer c.cache.mu.Unlock()
	delete(c.cache.entries, userID)
}

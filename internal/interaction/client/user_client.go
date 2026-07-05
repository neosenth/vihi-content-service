package client

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

const serviceNameHeader = "X-Service-Name"
const serviceName = "interaction-service"

// UserClient calls the internal user service for batch user resolution.
type UserClient struct {
	client  userv1connect.InternalUserServiceClient
	timeout time.Duration
}

// NewUserClient creates a client for the user service at baseURL.
func NewUserClient(baseURL string, timeout time.Duration) *UserClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	client := userv1connect.NewInternalUserServiceClient(httpClient, baseURL, connect.WithGRPC())
	return &UserClient{client: client, timeout: timeout}
}

// BatchGetUserSummaries returns user summaries for the given IDs (e.g. for GetContentLikes, Comment.User).
// Missing or invalid IDs are omitted from the map.
func (c *UserClient) BatchGetUserSummaries(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.UserSummary, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(userIDs))
	seen := make(map[string]bool)
	for _, id := range userIDs {
		s := id.String()
		if !seen[s] {
			seen[s] = true
			ids = append(ids, s)
		}
	}
	req := connect.NewRequest(&userv1.GetUsersBatchRequest{Ids: ids})
	req.Header().Set(serviceNameHeader, serviceName)
	resp, err := c.client.GetUsersBatch(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("user service GetUsersBatch: %w", err)
	}
	result := make(map[uuid.UUID]*models.UserSummary, len(resp.Msg.Users))
	for _, u := range resp.Msg.Users {
		if u == nil || u.Id == "" {
			continue
		}
		id, err := uuid.Parse(u.Id)
		if err != nil {
			continue
		}
		displayName := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if displayName == "" {
			displayName = u.Username
		}
		result[id] = &models.UserSummary{
			ID:          id,
			Username:    u.Username,
			DisplayName: displayName,
			AvatarURL:   u.AvatarUrl,
		}
	}
	return result, nil
}

// ResolveMentionedUserIDs resolves @username tokens to stable user IDs via authoritative user-service lookup.
// Unknown usernames are skipped silently by design.
func (c *UserClient) ResolveMentionedUserIDs(ctx context.Context, usernames []string) ([]uuid.UUID, error) {
	if len(usernames) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(usernames))
	normalized := make([]string, 0, len(usernames))
	for _, username := range usernames {
		u := strings.TrimSpace(strings.TrimPrefix(username, "@"))
		if u == "" {
			continue
		}
		key := strings.ToLower(u)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		normalized = append(normalized, u)
	}
	if len(normalized) == 0 {
		return nil, nil
	}

	ids := make([]uuid.UUID, 0, len(normalized))
	for _, username := range normalized {
		req := connect.NewRequest(&userv1.GetUserByUsernameRequest{Username: username})
		req.Header().Set(serviceNameHeader, serviceName)
		resp, err := c.client.GetUserByUsername(ctx, req)
		if err != nil || resp.Msg == nil || resp.Msg.User == nil || resp.Msg.User.Id == "" {
			continue
		}
		id, parseErr := uuid.Parse(resp.Msg.User.Id)
		if parseErr != nil {
			continue
		}
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		return strings.Compare(a.String(), b.String())
	})
	return slices.Compact(ids), nil
}

func (c *UserClient) GetBlockedUserIDs(ctx context.Context, requesterID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if requesterID == uuid.Nil || len(targetIDs) == 0 {
		return map[uuid.UUID]bool{}, nil
	}
	ids := make([]string, 0, len(targetIDs))
	seen := make(map[string]struct{}, len(targetIDs))
	for _, id := range targetIDs {
		if id == uuid.Nil || id == requesterID {
			continue
		}
		key := id.String()
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		ids = append(ids, key)
	}
	if len(ids) == 0 {
		return map[uuid.UUID]bool{}, nil
	}
	req := connect.NewRequest(&userv1.BatchGetBlockStatusesRequest{
		RequesterId:   requesterID.String(),
		TargetUserIds: ids,
	})
	req.Header().Set(serviceNameHeader, serviceName)
	resp, err := c.client.BatchGetBlockStatuses(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("user service BatchGetBlockStatuses: %w", err)
	}
	out := make(map[uuid.UUID]bool, len(resp.Msg.GetEntries()))
	for _, entry := range resp.Msg.GetEntries() {
		if entry == nil || !entry.GetBlocked() || entry.GetTargetUserId() == "" {
			continue
		}
		targetID, parseErr := uuid.Parse(entry.GetTargetUserId())
		if parseErr != nil {
			continue
		}
		out[targetID] = true
	}
	return out, nil
}

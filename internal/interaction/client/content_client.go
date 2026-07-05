package client

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/content/v1/contentv1connect"
)

// ContentClient calls InternalContentService for canonical content metadata.
type ContentClient struct {
	client  contentv1connect.InternalContentServiceClient
	timeout time.Duration
}

// NewContentClient creates a client for InternalContentService at baseURL.
func NewContentClient(baseURL string, timeout time.Duration) *ContentClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	client := contentv1connect.NewInternalContentServiceClient(httpClient, baseURL, connect.WithGRPC())
	return &ContentClient{client: client, timeout: timeout}
}

// BatchGetContentsByIDs returns canonical content records keyed by content_id.
func (c *ContentClient) BatchGetContentsByIDs(ctx context.Context, contentIDs []string) (map[string]*contentv1.Content, error) {
	if len(contentIDs) == 0 {
		return nil, nil
	}
	req := connect.NewRequest(&contentv1.BatchGetContentsByIdsRequest{ContentIds: contentIDs})
	req.Header().Set(serviceNameHeader, serviceName)
	resp, err := c.client.BatchGetContentsByIds(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("InternalContentService BatchGetContentsByIds: %w", err)
	}
	out := make(map[string]*contentv1.Content, len(resp.Msg.GetItems()))
	for _, item := range resp.Msg.GetItems() {
		if item == nil || strings.TrimSpace(item.GetContentId()) == "" {
			continue
		}
		out[item.GetContentId()] = item
	}
	return out, nil
}

// ThumbnailURL returns the canonical hero thumbnail URL for a content item, or "" if unavailable.
func (c *ContentClient) ThumbnailURL(ctx context.Context, contentID string) (string, error) {
	contentID = strings.TrimSpace(contentID)
	if contentID == "" {
		return "", nil
	}
	items, err := c.BatchGetContentsByIDs(ctx, []string{contentID})
	if err != nil {
		return "", err
	}
	if item := items[contentID]; item != nil && item.GetHeroMedia() != nil {
		return strings.TrimSpace(item.GetHeroMedia().GetThumbnailUrl()), nil
	}
	return "", nil
}

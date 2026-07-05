package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/locale"
	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/content/v1/contentv1connect"
)

type ContentClient struct {
	client      contentv1connect.InternalContentServiceClient
	serviceName string
}

type ContentClientConfig struct {
	BaseURL     string
	Timeout     time.Duration
	ServiceName string
}

func NewContentClient(cfg ContentClientConfig) *ContentClient {
	httpClient := &http.Client{Timeout: cfg.Timeout}
	return &ContentClient{
		client:      contentv1connect.NewInternalContentServiceClient(httpClient, cfg.BaseURL, connect.WithGRPC()),
		serviceName: cfg.ServiceName,
	}
}

func (c *ContentClient) UpsertHeroMedia(ctx context.Context, reqMsg *contentv1.UpsertHeroMediaRequest) error {
	req := connect.NewRequest(reqMsg)
	req.Header().Set("X-Service-Name", c.serviceName)
	if _, err := c.client.UpsertHeroMedia(ctx, req); err != nil {
		return fmt.Errorf("upsert hero media: %w", err)
	}
	return nil
}

func (c *ContentClient) GetContentByID(ctx context.Context, contentID string) (*contentv1.Content, error) {
	items, err := c.BatchGetContentsByIDs(ctx, []string{contentID})
	if err != nil {
		return nil, err
	}
	return items[contentID], nil
}

func (c *ContentClient) BatchGetContentsByIDs(ctx context.Context, contentIDs []string) (map[string]*contentv1.Content, error) {
	if len(contentIDs) == 0 {
		return map[string]*contentv1.Content{}, nil
	}
	req := connect.NewRequest(&contentv1.BatchGetContentsByIdsRequest{
		ContentIds:    contentIDs,
		LocaleContext: &commonv1.LocaleContext{Locale: locale.Default},
	})
	req.Header().Set("X-Service-Name", c.serviceName)
	resp, err := c.client.BatchGetContentsByIds(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("batch get content: %w", err)
	}
	out := make(map[string]*contentv1.Content, len(resp.Msg.GetItems()))
	for _, item := range resp.Msg.GetItems() {
		if item != nil && item.GetContentId() != "" {
			out[item.GetContentId()] = item
		}
	}
	return out, nil
}

func (c *ContentClient) CanArchiveContent(ctx context.Context, contentID, actorID string) (*contentv1.CanArchiveContentResponse, error) {
	req := connect.NewRequest(&contentv1.CanArchiveContentRequest{
		ContentId: contentID,
		ActorId:   actorID,
	})
	req.Header().Set("X-Service-Name", c.serviceName)
	resp, err := c.client.CanArchiveContent(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("can archive content: %w", err)
	}
	return resp.Msg, nil
}

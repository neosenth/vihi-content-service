package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	gigv1 "git.xsenth.com/neosenth/vihi-gen-go/gig/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/gig/v1/gigv1connect"
)

const serviceNameHeader = "X-Service-Name"

type GigClient struct {
	client gigv1connect.InternalGigServiceClient
}

func NewGigClient(baseURL string, timeout time.Duration) *GigClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	return &GigClient{
		client: gigv1connect.NewInternalGigServiceClient(httpClient, baseURL, connect.WithGRPC()),
	}
}

func (c *GigClient) CanArchiveContent(ctx context.Context, contentID, actorID string) (*gigv1.CanArchiveContentResponse, error) {
	req := connect.NewRequest(&gigv1.CanArchiveContentRequest{
		ContentId: contentID,
		ActorId:   actorID,
	})
	req.Header().Set(serviceNameHeader, "content-service")
	resp, err := c.client.CanArchiveContent(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("internal gig can archive content: %w", err)
	}
	return resp.Msg, nil
}

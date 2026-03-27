package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	jobv1 "git.xsenth.com/neosenth/vihi-gen-go/job/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/job/v1/jobv1connect"
)

const serviceNameHeader = "X-Service-Name"

type JobClient struct {
	client jobv1connect.InternalJobServiceClient
}

func NewJobClient(baseURL string, timeout time.Duration) *JobClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	return &JobClient{
		client: jobv1connect.NewInternalJobServiceClient(httpClient, baseURL, connect.WithGRPC()),
	}
}

func (c *JobClient) CanArchiveContent(ctx context.Context, contentID, actorID string) (*jobv1.CanArchiveContentResponse, error) {
	req := connect.NewRequest(&jobv1.CanArchiveContentRequest{
		ContentId: contentID,
		ActorId:   actorID,
	})
	req.Header().Set(serviceNameHeader, "content-service")
	resp, err := c.client.CanArchiveContent(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("internal job can archive content: %w", err)
	}
	return resp.Msg, nil
}

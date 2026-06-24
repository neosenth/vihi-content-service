package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

const serviceNameHeader = "X-Service-Name"

type UserClient struct {
	client userv1connect.InternalUserServiceClient
}

func NewUserClient(baseURL string, timeout time.Duration) *UserClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	return &UserClient{
		client: userv1connect.NewInternalUserServiceClient(httpClient, baseURL, connect.WithGRPC()),
	}
}

func (c *UserClient) GetBlockStatus(ctx context.Context, requesterID, targetUserID string) (bool, error) {
	req := connect.NewRequest(&userv1.GetBlockStatusRequest{
		RequesterId:  requesterID,
		TargetUserId: targetUserID,
	})
	req.Header().Set(serviceNameHeader, "content-service")
	resp, err := c.client.GetBlockStatus(ctx, req)
	if err != nil {
		return false, fmt.Errorf("internal user get block status: %w", err)
	}
	return resp.Msg.GetBlocked(), nil
}

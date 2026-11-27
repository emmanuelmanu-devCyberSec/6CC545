package rpcfiles

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestFetchSecureRequiresBearerToken(t *testing.T) {
	_, err := FetchSecure(
		context.Background(),
		"127.0.0.1:1",
		"node-b",
		time.Second,
		"",
		"",
		"",
		"node-b",
		"",
	)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated without a bearer token, got: %v", err)
	}
}

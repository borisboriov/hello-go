package rpc

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/borisboriov/hello-go/auth/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRPCErrors(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range []struct {
		name string
		ctx  context.Context
		err  error
		code codes.Code
	}{
		{"invalid", context.Background(), &service.ValidationError{Err: errors.New("bad email")}, codes.InvalidArgument},
		{"taken", context.Background(), service.ErrEmailTaken, codes.AlreadyExists},
		{"credentials", context.Background(), service.ErrInvalidCredentials, codes.Unauthenticated},
		{"internal", context.Background(), fmt.Errorf("db: %w", errors.New("down")), codes.Internal},
		{"deadline", context.Background(), context.DeadlineExceeded, codes.DeadlineExceeded},
		{"canceled ctx", canceled, errors.New("any"), codes.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := status.Code(rpcError(tt.ctx, tt.err)); got != tt.code {
				t.Fatalf("code=%s, want %s", got, tt.code)
			}
		})
	}
}

package rpc

import (
	"context"
	"testing"

	pb "github.com/borisboriov/hello-go/ledger/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestOwnerInterceptor(t *testing.T) {
	report := &grpc.UnaryServerInfo{FullMethod: pb.LedgerService_GetReportSummary_FullMethodName}
	ready := &grpc.UnaryServerInfo{FullMethod: pb.LedgerService_Ready_FullMethodName}
	for _, tt := range []struct {
		name   string
		info   *grpc.UnaryServerInfo
		values []string
		owner  int64
		code   codes.Code
	}{
		{"owner", report, []string{"42"}, 42, codes.OK},
		{"missing", report, nil, 0, codes.Unauthenticated},
		{"zero", report, []string{"0"}, 0, codes.Unauthenticated},
		{"negative", report, []string{"-1"}, 0, codes.Unauthenticated},
		{"not a number", report, []string{"alice"}, 0, codes.Unauthenticated},
		{"two owners", report, []string{"1", "2"}, 0, codes.Unauthenticated},
		{"ready without owner", ready, nil, 0, codes.OK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.values != nil {
				md := metadata.MD{}
				md.Append(OwnerMetadataKey, tt.values...)
				ctx = metadata.NewIncomingContext(ctx, md)
			}
			var seen int64
			called := false
			_, err := OwnerInterceptor(ctx, nil, tt.info, func(ctx context.Context, _ any) (any, error) {
				called, seen = true, owner(ctx)
				return nil, nil
			})
			if status.Code(err) != tt.code || seen != tt.owner || called != (tt.code == codes.OK) {
				t.Fatalf("err=%v owner=%d called=%t", err, seen, called)
			}
		})
	}
}

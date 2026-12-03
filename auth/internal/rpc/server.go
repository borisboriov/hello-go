// Package rpc публикует сервис Auth по gRPC.
package rpc

import (
	"context"
	"errors"
	"log"
	"time"

	pb "github.com/borisboriov/hello-go/auth/auth/v1"
	"github.com/borisboriov/hello-go/auth/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type Server struct {
	pb.UnimplementedAuthServiceServer
	Service *service.Service
	Probe   func(context.Context) error
}

func rpcError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	var invalid *service.ValidationError
	switch {
	case errors.As(err, &invalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrEmailTaken):
		return status.Error(codes.AlreadyExists, "user already exists")
	case errors.Is(err, service.ErrInvalidCredentials):
		return status.Error(codes.Unauthenticated, "invalid email or password")
	default:
		log.Printf("auth: %v", err)
		return status.Error(codes.Internal, "internal server error")
	}
}

func (s *Server) Register(ctx context.Context, r *pb.Credentials) (*pb.User, error) {
	user, err := s.Service.Register(ctx, r.GetEmail(), r.GetPassword())
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	log.Printf("auth: registered user id=%d", user.ID)
	return &pb.User{Id: user.ID, Email: user.Email}, nil
}

func (s *Server) Login(ctx context.Context, r *pb.Credentials) (*pb.LoginResponse, error) {
	token, err := s.Service.Login(ctx, r.GetEmail(), r.GetPassword())
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	return &pb.LoginResponse{
		AccessToken: token.Value,
		TokenType:   "Bearer",
		ExpiresIn:   int64(time.Until(token.ExpiresAt).Round(time.Second) / time.Second),
		ExpiresAt:   token.ExpiresAt.Unix(),
	}, nil
}

func (s *Server) Ready(ctx context.Context, _ *emptypb.Empty) (*emptypb.Empty, error) {
	if err := s.Probe(ctx); err != nil {
		return nil, status.Error(codes.Unavailable, "storage unavailable")
	}
	return &emptypb.Empty{}, nil
}

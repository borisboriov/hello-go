package rpc

import (
	"context"
	"errors"
	"log"

	"github.com/borisboriov/hello-go/ledger"
	pb "github.com/borisboriov/hello-go/ledger/ledger/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type Server struct {
	pb.UnimplementedLedgerServiceServer
	Service ledger.Service
	Probe   func(context.Context) error
}

func rpcError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	var invalid *ledger.ValidationError
	switch {
	case errors.As(err, &invalid), errors.Is(err, ledger.ErrInvalidReportDates):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, ledger.ErrBudgetExceeded):
		return status.Error(codes.FailedPrecondition, "budget exceeded")
	default:
		log.Printf("ledger: %v", err)
		return status.Error(codes.Internal, "internal server error")
	}
}

func transaction(t *pb.Transaction) ledger.Transaction {
	return ledger.Transaction{Amount: int(t.GetAmount()), Category: t.GetCategory(), Description: t.GetDescription(), Date: t.GetDate()}
}

func message(t ledger.Transaction) *pb.Transaction {
	return &pb.Transaction{Id: int64(t.ID), Amount: int64(t.Amount), Category: t.Category, Description: t.Description, Date: t.Date}
}

func (s *Server) AddTransaction(ctx context.Context, r *pb.CreateTransactionRequest) (*pb.Transaction, error) {
	t, err := s.Service.CreateTransaction(ctx, transaction(r.GetTransaction()))
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	return message(t), nil
}

func (s *Server) ListTransactions(ctx context.Context, _ *emptypb.Empty) (*pb.ListTransactionsResponse, error) {
	list, err := s.Service.ListTransactions(ctx)
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	out := new(pb.ListTransactionsResponse)
	for _, t := range list {
		out.Transactions = append(out.Transactions, message(t))
	}
	return out, nil
}

func (s *Server) SetBudget(ctx context.Context, r *pb.CreateBudgetRequest) (*pb.Budget, error) {
	b := r.GetBudget()
	err := s.Service.SetBudget(ctx, ledger.Budget{Category: b.GetCategory(), Limit: int(b.GetLimit())})
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	return b, nil
}

func (s *Server) ListBudgets(ctx context.Context, _ *emptypb.Empty) (*pb.ListBudgetsResponse, error) {
	list, err := s.Service.ListBudgets(ctx)
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	out := new(pb.ListBudgetsResponse)
	for _, b := range list {
		out.Budgets = append(out.Budgets, &pb.Budget{Category: b.Category, Limit: int64(b.Limit)})
	}
	return out, nil
}

func (s *Server) GetReportSummary(ctx context.Context, r *pb.ReportSummaryRequest) (*pb.ReportSummaryResponse, error) {
	summary, err := s.Service.GetReportSummary(ctx, r.From, r.To)
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	out := &pb.ReportSummaryResponse{From: summary.From, To: summary.To, Total: summary.Total}
	for _, c := range summary.Categories {
		out.Categories = append(out.Categories, &pb.CategoryTotal{Category: c.Category, Amount: c.Amount})
	}
	return out, nil
}

func (s *Server) ImportTransactions(ctx context.Context, r *pb.ImportRequest) (*pb.ImportResponse, error) {
	if r.Workers < 0 {
		return nil, status.Error(codes.InvalidArgument, "workers must be non-negative")
	}
	tx := make([]ledger.Transaction, len(r.Transactions))
	for i, t := range r.Transactions {
		tx[i] = transaction(t)
	}
	summary, err := s.Service.ImportTransactions(ctx, tx, int(r.Workers))
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	out := &pb.ImportResponse{Accepted: summary.Accepted, Rejected: summary.Rejected}
	for _, e := range summary.Errors {
		out.Errors = append(out.Errors, &pb.ImportError{Index: int64(e.Index), Error: status.Convert(rpcError(ctx, e.Err)).Message()})
	}
	return out, nil
}

func (s *Server) Ready(ctx context.Context, _ *emptypb.Empty) (*emptypb.Empty, error) {
	if err := s.Probe(ctx); err != nil {
		return nil, status.Error(codes.Unavailable, "storage unavailable")
	}
	return &emptypb.Empty{}, nil
}

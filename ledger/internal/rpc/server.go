package rpc

import (
	"context"
	"errors"
	"log"
	"strconv"

	"github.com/borisboriov/hello-go/ledger"
	pb "github.com/borisboriov/hello-go/ledger/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// OwnerMetadataKey — запись метаданных gRPC с идентификатором владельца данных.
// Gateway берёт его только из проверенного JWT; порт Ledger закрыт сетью Compose.
const OwnerMetadataKey = "x-user-id"

type Server struct {
	pb.UnimplementedLedgerServiceServer
	Service ledger.Service
	Probe   func(context.Context) error
}

type ownerKey struct{}

// OwnerInterceptor по умолчанию отклоняет вызовы без владельца. Исключение —
// проверка готовности, которую Gateway выполняет до входа пользователя.
func OwnerInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if info.FullMethod == pb.LedgerService_Ready_FullMethodName {
		return handler(ctx, req)
	}
	md, _ := metadata.FromIncomingContext(ctx)
	values := md.Get(OwnerMetadataKey)
	if len(values) != 1 {
		return nil, status.Error(codes.Unauthenticated, "owner is required")
	}
	id, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil || id <= 0 {
		return nil, status.Error(codes.Unauthenticated, "owner is required")
	}
	return handler(context.WithValue(ctx, ownerKey{}, id), req)
}

func owner(ctx context.Context) int64 {
	id, _ := ctx.Value(ownerKey{}).(int64)
	return id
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
	case errors.Is(err, ledger.ErrOwnerRequired):
		return status.Error(codes.Unauthenticated, "owner is required")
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
	t, err := s.Service.CreateTransaction(ctx, owner(ctx), transaction(r.GetTransaction()))
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	return message(t), nil
}

func (s *Server) ListTransactions(ctx context.Context, _ *emptypb.Empty) (*pb.ListTransactionsResponse, error) {
	list, err := s.Service.ListTransactions(ctx, owner(ctx))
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
	err := s.Service.SetBudget(ctx, owner(ctx), ledger.Budget{Category: b.GetCategory(), Limit: int(b.GetLimit())})
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	return b, nil
}

func (s *Server) ListBudgets(ctx context.Context, _ *emptypb.Empty) (*pb.ListBudgetsResponse, error) {
	list, err := s.Service.ListBudgets(ctx, owner(ctx))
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
	summary, err := s.Service.GetReportSummary(ctx, owner(ctx), r.From, r.To)
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	out := &pb.ReportSummaryResponse{From: summary.From, To: summary.To, Total: summary.Total}
	for _, c := range summary.Categories {
		out.Categories = append(out.Categories, &pb.CategoryTotal{Category: c.Category, Amount: c.Amount, Limit: c.Limit, LimitPercent: c.LimitPercent})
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
	summary, err := s.Service.ImportTransactions(ctx, owner(ctx), tx, int(r.Workers))
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	out := &pb.ImportResponse{Accepted: summary.Accepted, Rejected: summary.Rejected}
	for _, e := range summary.Errors {
		out.Errors = append(out.Errors, &pb.ImportError{Index: int64(e.Index), Error: status.Convert(rpcError(ctx, e.Err)).Message()})
	}
	return out, nil
}

func (s *Server) ImportTransactionsCSV(ctx context.Context, r *pb.ImportCSVRequest) (*pb.ImportCSVResponse, error) {
	if r.Workers < 0 {
		return nil, status.Error(codes.InvalidArgument, "workers must be non-negative")
	}
	summary, err := s.Service.ImportCSV(ctx, owner(ctx), r.Data, int(r.Workers))
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	out := &pb.ImportCSVResponse{Accepted: summary.Accepted, Rejected: summary.Rejected}
	for _, e := range summary.Errors {
		out.Errors = append(out.Errors, &pb.CSVImportError{Row: int64(e.Row), Line: int64(e.Line), Error: status.Convert(rpcError(ctx, e.Err)).Message()})
	}
	return out, nil
}

func (s *Server) ExportTransactionsCSV(ctx context.Context, r *pb.ExportCSVRequest) (*pb.ExportCSVResponse, error) {
	data, err := s.Service.ExportCSV(ctx, owner(ctx), r.From, r.To)
	if err != nil {
		return nil, rpcError(ctx, err)
	}
	return &pb.ExportCSVResponse{Data: data}, nil
}

func (s *Server) Ready(ctx context.Context, _ *emptypb.Empty) (*emptypb.Empty, error) {
	if err := s.Probe(ctx); err != nil {
		return nil, status.Error(codes.Unavailable, "storage unavailable")
	}
	return &emptypb.Empty{}, nil
}

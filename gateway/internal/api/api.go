package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	authpb "github.com/borisboriov/hello-go/gateway/auth/v1"
	"github.com/borisboriov/hello-go/gateway/docs"
	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

const contentType = "application/json; charset=utf-8"

// Config собирает зависимости HTTP-слоя. Timeout = 0 означает RequestTimeoutFromEnv.
type Config struct {
	Ledger  pb.LedgerServiceClient
	Auth    authpb.AuthServiceClient
	Tokens  *Verifier
	Timeout time.Duration
}

type Handler struct {
	service pb.LedgerServiceClient
	auth    authpb.AuthServiceClient
}

// New подключает маршруты и middleware ко всему HTTP-слою. Финансовые маршруты
// доступны только с действительным JWT (см. RequireAuth).
func New(cfg Config) http.Handler {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = RequestTimeoutFromEnv()
	}
	h := &Handler{service: cfg.Ledger, auth: cfg.Auth}
	return Logging(Timeout(timeout)(RequireAuth(cfg.Tokens)(http.HandlerFunc(h.serveHTTP))))
}

func (h *Handler) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", contentType)
	switch r.URL.Path {
	case "/api/auth/register":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.register(w, r)
	case "/api/auth/login":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.login(w, r)
	case "/api/transactions":
		switch r.Method {
		case http.MethodPost:
			h.createTransaction(w, r)
		case http.MethodGet:
			h.listTransactions(w, r)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case "/api/transactions/bulk":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.importTransactions(w, r)
	case "/api/transactions/import.csv":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.importCSV(w, r)
	case "/api/transactions/export.csv":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		h.exportCSV(w, r)
	case "/api/budgets":
		switch r.Method {
		case http.MethodPost:
			h.createBudget(w, r)
		case http.MethodGet:
			h.listBudgets(w, r)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case "/api/reports/summary":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		h.reportSummary(w, r)
	case "/ready":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		if _, err := h.service.Ready(r.Context(), &emptypb.Empty{}); err != nil {
			writeError(w, http.StatusServiceUnavailable, "ledger unavailable")
			return
		}
		if _, err := h.auth.Ready(r.Context(), &emptypb.Empty{}); err != nil {
			writeError(w, http.StatusServiceUnavailable, "auth unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	case "/ping":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "pong"})
	case "/openapi.yaml":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(docs.OpenAPI)
	case "/docs":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(docs.SwaggerUI)
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (h *Handler) createTransaction(w http.ResponseWriter, r *http.Request) {
	var request CreateTransactionRequest
	if err := decodeJSON(w, r, &request, "object"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tx, err := h.service.AddTransaction(r.Context(), &pb.CreateTransactionRequest{Transaction: request.message()})
	if err != nil {
		writeLedgerError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, transactionResponse(tx))
}

func (h *Handler) listTransactions(w http.ResponseWriter, r *http.Request) {
	transactions, err := h.service.ListTransactions(r.Context(), &emptypb.Empty{})
	if err != nil {
		writeLedgerError(w, r, err)
		return
	}
	response := make([]TransactionResponse, 0, len(transactions.Transactions))
	for _, tx := range transactions.Transactions {
		response = append(response, transactionResponse(tx))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createBudget(w http.ResponseWriter, r *http.Request) {
	var request CreateBudgetRequest
	if err := decodeJSON(w, r, &request, "object"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, err := h.service.SetBudget(r.Context(), &pb.CreateBudgetRequest{Budget: &pb.Budget{Category: request.Category, Limit: int64(request.Limit)}})
	if err != nil {
		writeLedgerError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, BudgetResponse{Category: b.Category, Limit: int(b.Limit)})
}

func (h *Handler) listBudgets(w http.ResponseWriter, r *http.Request) {
	budgets, err := h.service.ListBudgets(r.Context(), &emptypb.Empty{})
	if err != nil {
		writeLedgerError(w, r, err)
		return
	}
	response := make([]BudgetResponse, 0, len(budgets.Budgets))
	for _, b := range budgets.Budgets {
		response = append(response, BudgetResponse{Category: b.Category, Limit: int(b.Limit)})
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) reportSummary(w http.ResponseWriter, r *http.Request) {
	report, err := h.service.GetReportSummary(r.Context(), &pb.ReportSummaryRequest{From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to")})
	if err != nil {
		writeLedgerError(w, r, err)
		return
	}
	out := reportResponse{From: report.From, To: report.To, Total: report.Total, Categories: make([]categoryTotal, 0, len(report.Categories))}
	for _, c := range report.Categories {
		out.Categories = append(out.Categories, categoryTotal{Category: c.Category, Amount: c.Amount, Limit: c.Limit, LimitPercent: c.LimitPercent})
	}
	writeJSON(w, http.StatusOK, out)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any, kind string) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	// Принимается ровно одно JSON-значение без второго значения или мусора.
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("request body must contain a single JSON %s", kind)
	}
	return nil
}

func writeLedgerError(w http.ResponseWriter, r *http.Request, err error) {
	status, message := ledgerErrorResponse(r, err)
	writeError(w, status, message)
}

func requestAborted(r *http.Request, err error) bool {
	// Драйвер БД не всегда оборачивает ошибку контекста, поэтому проверяем и сам ctx.
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || r.Context().Err() != nil {
		log.Printf("request aborted path=%s: %v", r.URL.Path, err)
		return true
	}
	return false
}

func ledgerErrorResponse(r *http.Request, err error) (int, string) {
	if requestAborted(r, err) {
		return TimeoutStatus, "request timeout or canceled"
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest, status.Convert(err).Message()
	case codes.FailedPrecondition, codes.Aborted:
		return http.StatusConflict, "budget exceeded"
	case codes.Unauthenticated:
		return http.StatusUnauthorized, "authentication required"
	case codes.Canceled, codes.DeadlineExceeded:
		return TimeoutStatus, "request timeout or canceled"
	}
	log.Printf("ledger error: %v", err)
	return http.StatusInternalServerError, "internal server error"
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write response: %v", err)
	}
}

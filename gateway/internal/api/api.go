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

	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

const contentType = "application/json; charset=utf-8"

type Handler struct{ service pb.LedgerServiceClient }

// NewHandler подключает маршруты и middleware ко всему HTTP-слою.
// Таймаут берётся из REQUEST_TIMEOUT (по умолчанию DefaultRequestTimeout).
func NewHandler(service pb.LedgerServiceClient) http.Handler {
	return NewHandlerWithTimeout(service, RequestTimeoutFromEnv())
}

// NewHandlerWithTimeout позволяет задать таймаут явно (например, в тестах).
func NewHandlerWithTimeout(service pb.LedgerServiceClient, timeout time.Duration) http.Handler {
	h := &Handler{service: service}
	return Logging(Timeout(timeout)(http.HandlerFunc(h.serveHTTP)))
}

func (h *Handler) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", contentType)
	switch r.URL.Path {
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
		report, err := h.service.GetReportSummary(r.Context(), &pb.ReportSummaryRequest{From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to")})
		if err != nil {
			writeLedgerError(w, r, err)
			return
		}
		out := reportResponse{From: report.From, To: report.To, Total: report.Total, Categories: make([]categoryTotal, 0, len(report.Categories))}
		for _, c := range report.Categories {
			out.Categories = append(out.Categories, categoryTotal{Category: c.Category, Amount: c.Amount})
		}
		writeJSON(w, http.StatusOK, out)
	case "/ready":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		if _, err := h.service.Ready(r.Context(), &emptypb.Empty{}); err != nil {
			writeError(w, http.StatusServiceUnavailable, "ledger unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	case "/ping":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "pong"})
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

func ledgerErrorResponse(r *http.Request, err error) (int, string) {
	// Драйвер БД не всегда оборачивает ошибку контекста, поэтому проверяем и сам ctx.
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || r.Context().Err() != nil {
		log.Printf("request aborted path=%s: %v", r.URL.Path, err)
		return TimeoutStatus, "request timeout or canceled"
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest, status.Convert(err).Message()
	case codes.FailedPrecondition, codes.Aborted:
		return http.StatusConflict, "budget exceeded"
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

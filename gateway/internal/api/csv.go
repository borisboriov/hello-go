package api

import (
	"io"
	"net/http"
	"strconv"

	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
)

type csvImportResponse struct {
	Accepted int64                    `json:"accepted"`
	Rejected int64                    `json:"rejected"`
	Errors   []csvImportErrorResponse `json:"errors"`
}

// csvImportErrorResponse указывает на исходную запись: row — номер записи данных
// с единицы, line — строка файла, где запись начинается.
type csvImportErrorResponse struct {
	Row   int64  `json:"row"`
	Line  int64  `json:"line"`
	Error string `json:"error"`
}

func workersParam(r *http.Request) (int, bool) {
	query := r.URL.Query()
	if !query.Has("workers") {
		return 0, true
	}
	workers, err := strconv.Atoi(query.Get("workers"))
	return workers, err == nil && workers > 0
}

// importCSV передаёт файл в Ledger без изменений: разбор, проверка заголовка и
// бизнес-правила выполняются там. Размер тела ограничен middleware Timeout (1 MiB).
func (h *Handler) importCSV(w http.ResponseWriter, r *http.Request) {
	workers, ok := workersParam(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "workers must be a positive integer")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	summary, err := h.service.ImportTransactionsCSV(r.Context(), &pb.ImportCSVRequest{Data: data, Workers: int64(workers)})
	if err != nil {
		writeLedgerError(w, r, err)
		return
	}
	response := csvImportResponse{Accepted: summary.Accepted, Rejected: summary.Rejected, Errors: make([]csvImportErrorResponse, 0, len(summary.Errors))}
	for _, failure := range summary.Errors {
		response.Errors = append(response.Errors, csvImportErrorResponse{Row: failure.Row, Line: failure.Line, Error: failure.Error})
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) exportCSV(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	export, err := h.service.ExportTransactionsCSV(r.Context(), &pb.ExportCSVRequest{From: query.Get("from"), To: query.Get("to")})
	if err != nil {
		writeLedgerError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="transactions.csv"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(export.Data)
}

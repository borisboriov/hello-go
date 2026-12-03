// Package ledger предоставляет интерфейс приложения и фабрику для внешних слоёв.
package ledger

import (
	"context"
	"io"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

type Budget = domain.Budget
type Transaction = domain.Transaction
type CategoryTotal = domain.CategoryTotal
type ReportSummary = domain.ReportSummary
type BulkImportSummary = domain.BulkImportSummary
type BulkImportError = domain.BulkImportError
type CSVImportSummary = domain.CSVImportSummary
type CSVImportError = domain.CSVImportError
type Validatable = domain.Validatable
type ValidationError = domain.ValidationError

var ErrBudgetExceeded = domain.ErrBudgetExceeded
var ErrInvalidReportDates = domain.ErrInvalidReportDates
var ErrOwnerRequired = domain.ErrOwnerRequired

func CheckValid(v Validatable) error { return domain.CheckValid(v) }

// Service — внешний интерфейс Ledger. Все методы работают с данными владельца userID.
type Service interface {
	SetBudget(ctx context.Context, userID int64, b Budget) error
	ListBudgets(ctx context.Context, userID int64) ([]Budget, error)
	AddTransaction(ctx context.Context, userID int64, tx Transaction) error
	CreateTransaction(ctx context.Context, userID int64, tx Transaction) (Transaction, error)
	// ImportTransactions returns the finished attempts even when the context is canceled.
	// A worker count of zero selects the default.
	ImportTransactions(ctx context.Context, userID int64, transactions []Transaction, workers int) (BulkImportSummary, error)
	// ImportCSV разбирает весь файл до записи и сохраняет пригодные записи через ImportTransactions.
	ImportCSV(ctx context.Context, userID int64, data []byte, workers int) (CSVImportSummary, error)
	// ExportCSV выгружает расходы за период; пустые from и to снимают ограничение.
	ExportCSV(ctx context.Context, userID int64, from, to string) ([]byte, error)
	ListTransactions(ctx context.Context, userID int64) ([]Transaction, error)
	LoadBudgets(ctx context.Context, userID int64, r io.Reader) error
	GetReportSummary(ctx context.Context, userID int64, from, to string) (ReportSummary, error)
}

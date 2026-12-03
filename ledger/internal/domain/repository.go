package domain

import (
	"context"
	"fmt"
)

// Все методы репозиториев работают только с данными владельца userID.

type BudgetRepository interface {
	SetBudget(ctx context.Context, userID int64, b Budget) error
	FindBudget(ctx context.Context, userID int64, category string) (Budget, error)
	ListBudgets(ctx context.Context, userID int64) ([]Budget, error)
}
type ExpenseRepository interface {
	InsertTransaction(ctx context.Context, userID int64, tx Transaction) (Transaction, error)
	ListTransactions(ctx context.Context, userID int64) ([]Transaction, error)
	SumByCategory(ctx context.Context, userID int64, category string) (int64, error)
}
type Repositories struct {
	Budgets  BudgetRepository
	Expenses ExpenseRepository
}

// WithinTransaction передаёт репозитории одной транзакции. Найденный бюджет
// блокируется до завершения callback, ошибка callback отменяет изменения.
type TransactionRunner interface {
	WithinTransaction(context.Context, func(Repositories) error) error
}
type ReportRepository interface {
	// ReportCategories возвращает категории расходов за период [from, to].
	ReportCategories(ctx context.Context, userID int64, from, to string) ([]string, error)
	// SumByCategoryPeriod возвращает сумму расходов категории за период в копейках.
	SumByCategoryPeriod(ctx context.Context, userID int64, category, from, to string) (int64, error)
	// BudgetLimits возвращает текущие лимиты владельца по категориям в копейках.
	BudgetLimits(ctx context.Context, userID int64) (map[string]int64, error)
}

// ExportRepository выгружает расходы за период. Пустые from и to снимают ограничение.
type ExportRepository interface {
	ExportTransactions(ctx context.Context, userID int64, from, to string) ([]Transaction, error)
}

// ReportCache хранит отчёты. DeletePrefix удаляет все отчёты владельца после
// изменения лимита, потому что процент зависит от текущего лимита.
type ReportCache interface {
	Get(context.Context, string) (ReportSummary, error)
	Set(context.Context, string, ReportSummary) error
	DeletePrefix(context.Context, string) error
}

// BudgetCache хранит список бюджетов владельца под одним ключом. Get возвращает
// ErrCacheMiss, если значения нет; Delete вызывается после изменения бюджета.
type BudgetCache interface {
	Get(context.Context, string) ([]Budget, error)
	Set(context.Context, string, []Budget) error
	Delete(context.Context, string) error
}

// BudgetsCacheKey — ключ списка бюджетов владельца.
func BudgetsCacheKey(userID int64) string { return fmt.Sprintf("budgets:user:%d", userID) }

// ReportCachePrefix — общий префикс отчётов владельца. Версия v2 в ключе
// отделяет формат с лимитами от значений, записанных до его появления.
func ReportCachePrefix(userID int64) string {
	return fmt.Sprintf("report:summary:v2:user:%d:", userID)
}

// ReportCacheKey — ключ отчёта владельца за период.
func ReportCacheKey(userID int64, from, to string) string {
	return ReportCachePrefix(userID) + from + ":" + to
}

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
	Versions CacheVersionRepository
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

type CacheVersionRepository interface {
	CacheVersions(ctx context.Context, userID int64) (CacheVersions, error)
	AdvanceCacheVersions(ctx context.Context, userID int64, budgetsChanged bool) error
}

type CacheVersions struct {
	Report  int64
	Budgets int64
}

type ReportCache interface {
	Get(context.Context, string) (ReportSummary, error)
	Set(context.Context, string, ReportSummary) error
}

type BudgetCache interface {
	Get(context.Context, string) ([]Budget, error)
	Set(context.Context, string, []Budget) error
}

func BudgetsCacheKey(userID, version int64) string {
	return fmt.Sprintf("budgets:v2:user:%d:rev:%d", userID, version)
}

func ReportCacheKey(userID, version int64, from, to string) string {
	return fmt.Sprintf("report:summary:v3:user:%d:rev:%d:%s:%s", userID, version, from, to)
}

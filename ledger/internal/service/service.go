package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

type Service struct {
	repos        domain.Repositories
	transactions domain.TransactionRunner
	reports      domain.ReportRepository
	cache        domain.ReportCache
	budgetCache  domain.BudgetCache
	export       domain.ExportRepository
}

func New(repos domain.Repositories, transactions domain.TransactionRunner, reports domain.ReportRepository, cache domain.ReportCache, budgetCache domain.BudgetCache) *Service {
	return &Service{repos: repos, transactions: transactions, reports: reports, cache: cache, budgetCache: budgetCache}
}

// WithExport подключает репозиторий выгрузки CSV.
func (s *Service) WithExport(export domain.ExportRepository) *Service {
	s.export = export
	return s
}

func checkOwner(userID int64) error {
	if userID <= 0 {
		return domain.ErrOwnerRequired
	}
	return nil
}

func (s *Service) SetBudget(ctx context.Context, userID int64, b domain.Budget) error {
	if err := checkOwner(userID); err != nil {
		return err
	}
	if err := b.Validate(); err != nil {
		return &domain.ValidationError{Err: err}
	}
	return s.transactions.WithinTransaction(ctx, func(repos domain.Repositories) error {
		if err := repos.Budgets.SetBudget(ctx, userID, b); err != nil {
			return err
		}
		return advanceCacheVersions(ctx, repos.Versions, userID, true)
	})
}

func (s *Service) ListBudgets(ctx context.Context, userID int64) ([]domain.Budget, error) {
	if err := checkOwner(userID); err != nil {
		return nil, err
	}
	load := func() ([]domain.Budget, error) { return s.repos.Budgets.ListBudgets(ctx, userID) }
	if s.budgetCache == nil {
		return load()
	}
	key := func(v domain.CacheVersions) string { return domain.BudgetsCacheKey(userID, v.Budgets) }
	return readThrough(ctx, s.repos.Versions, userID, "budgets", key, s.budgetCache, load,
		func(budgets []domain.Budget) bool { return budgets != nil })
}

func (s *Service) ListTransactions(ctx context.Context, userID int64) ([]domain.Transaction, error) {
	if err := checkOwner(userID); err != nil {
		return nil, err
	}
	return s.repos.Expenses.ListTransactions(ctx, userID)
}

func (s *Service) AddTransaction(ctx context.Context, userID int64, tx domain.Transaction) error {
	_, err := s.CreateTransaction(ctx, userID, tx)
	return err
}

func (s *Service) CreateTransaction(ctx context.Context, userID int64, tx domain.Transaction) (domain.Transaction, error) {
	if err := checkOwner(userID); err != nil {
		return domain.Transaction{}, err
	}
	if err := tx.Validate(); err != nil {
		return domain.Transaction{}, &domain.ValidationError{Err: err}
	}
	if tx.Date == "" {
		tx.Date = time.Now().UTC().Format(time.DateOnly)
	}
	var result domain.Transaction
	err := s.transactions.WithinTransaction(ctx, func(repos domain.Repositories) error {
		budget, err := repos.Budgets.FindBudget(ctx, userID, tx.Category)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if err == nil {
			spent, err := repos.Expenses.SumByCategory(ctx, userID, tx.Category)
			if err != nil {
				return err
			}
			if int64(tx.Amount) > int64(budget.Limit)-spent {
				return domain.ErrBudgetExceeded
			}
		}
		result, err = repos.Expenses.InsertTransaction(ctx, userID, tx)
		if err != nil {
			return err
		}
		return advanceCacheVersions(ctx, repos.Versions, userID, false)
	})
	if err != nil {
		return domain.Transaction{}, err
	}
	return result, nil
}

func (s *Service) LoadBudgets(ctx context.Context, userID int64, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("не удалось прочитать бюджеты: %w", err)
	}
	var loaded []domain.Budget
	if err := json.Unmarshal(data, &loaded); err != nil {
		return fmt.Errorf("не удалось разобрать JSON бюджетов: %w", err)
	}
	for i, b := range loaded {
		if err := s.SetBudget(ctx, userID, b); err != nil {
			return fmt.Errorf("не удалось загрузить бюджет %d: %w", i+1, err)
		}
	}
	return nil
}

// validPeriod проверяет даты отчёта и выгрузки: обе в формате YYYY-MM-DD, from <= to.
func validPeriod(from, to string) bool {
	start, errFrom := time.Parse(time.DateOnly, from)
	end, errTo := time.Parse(time.DateOnly, to)
	return errFrom == nil && errTo == nil && start.Year() >= 1 && end.Year() >= 1 && !start.After(end)
}

func (s *Service) GetReportSummary(ctx context.Context, userID int64, from, to string) (domain.ReportSummary, error) {
	if err := checkOwner(userID); err != nil {
		return domain.ReportSummary{}, err
	}
	if !validPeriod(from, to) {
		return domain.ReportSummary{}, domain.ErrInvalidReportDates
	}
	load := func() (domain.ReportSummary, error) { return s.calculateReport(ctx, userID, from, to) }
	if s.cache == nil {
		return load()
	}
	key := func(v domain.CacheVersions) string { return domain.ReportCacheKey(userID, v.Report, from, to) }
	return readThrough(ctx, s.repos.Versions, userID, "report", key, s.cache, load, func(report domain.ReportSummary) bool {
		return report.From == from && report.To == to && report.Categories != nil
	})
}

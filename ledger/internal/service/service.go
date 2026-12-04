package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

type Service struct {
	reportLocks  [32]sync.RWMutex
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
	if err := s.repos.Budgets.SetBudget(ctx, userID, b); err != nil {
		return err
	}
	// Запись уже в БД: сбой кеша не отменяет её, устаревшие данные живут не дольше TTL.
	key := domain.BudgetsCacheKey(userID)
	if s.budgetCache != nil {
		if err := s.budgetCache.Delete(ctx, key); err != nil {
			log.Printf("budgets cache invalidation failed key=%s: %v", key, err)
		} else {
			log.Printf("budgets cache invalidated key=%s", key)
		}
	}
	s.invalidateReports(ctx, userID)
	return nil
}

func (s *Service) invalidateReports(ctx context.Context, userID int64) {
	if s.cache == nil {
		return
	}
	// Дожидаемся расчётов, которые могли прочитать расходы до записи в БД.
	lock := &s.reportLocks[userID%int64(len(s.reportLocks))]
	lock.Lock()
	defer lock.Unlock()
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	prefix := domain.ReportCachePrefix(userID)
	if err := s.cache.DeletePrefix(cleanup, prefix); err != nil {
		log.Printf("report cache invalidation failed prefix=%s: %v", prefix, err)
	} else {
		log.Printf("report cache invalidated prefix=%s", prefix)
	}
}

func (s *Service) ListBudgets(ctx context.Context, userID int64) ([]domain.Budget, error) {
	if err := checkOwner(userID); err != nil {
		return nil, err
	}
	key := domain.BudgetsCacheKey(userID)
	if s.budgetCache != nil {
		result, err := s.budgetCache.Get(ctx, key)
		if err == nil && result != nil {
			log.Printf("budgets cache hit key=%s", key)
			if err := ctx.Err(); err != nil {
				return result, err
			}
			return result, nil
		}
		if err != nil && !errors.Is(err, domain.ErrCacheMiss) {
			log.Printf("budgets cache read failed key=%s: %v", key, err)
		}
	}
	log.Printf("budgets cache miss key=%s", key)
	result, err := s.repos.Budgets.ListBudgets(ctx, userID)
	if err != nil {
		return nil, err
	}
	if s.budgetCache != nil {
		if err := s.budgetCache.Set(ctx, key, result); err != nil {
			log.Printf("budgets cache write failed: %v", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return result, nil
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
	result, err := s.createTransaction(ctx, userID, tx)
	if err != nil {
		return result, err
	}
	s.invalidateReports(ctx, userID)
	return result, ctx.Err()
}

func (s *Service) createTransaction(ctx context.Context, userID int64, tx domain.Transaction) (domain.Transaction, error) {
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
		return err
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
	key := domain.ReportCacheKey(userID, from, to)
	if s.cache != nil {
		lock := &s.reportLocks[userID%int64(len(s.reportLocks))]
		lock.RLock()
		defer lock.RUnlock()
		result, err := s.cache.Get(ctx, key)
		if err == nil && result.From == from && result.To == to && result.Categories != nil {
			log.Printf("report cache hit key=%s", key)
			if err := ctx.Err(); err != nil {
				return result, err
			}
			return result, nil
		}
		if err != nil && !errors.Is(err, domain.ErrCacheMiss) {
			log.Printf("report cache read failed key=%s: %v", key, err)
		}
	}
	log.Printf("report cache miss key=%s", key)
	result, err := s.calculateReport(ctx, userID, from, to)
	if err != nil {
		return domain.ReportSummary{}, err
	}
	if s.cache != nil {
		if err := s.cache.Set(ctx, key, result); err != nil {
			log.Printf("report cache write failed: %v", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return result, nil
}

package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

type querier interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type Store struct{ db querier }

func New(db *sql.DB) *Store { return &Store{db: db} }

var _ domain.BudgetRepository = (*Store)(nil)
var _ domain.ExpenseRepository = (*Store)(nil)
var _ domain.ReportRepository = (*Store)(nil)
var _ domain.ExportRepository = (*Store)(nil)

func (s *Store) SetBudget(ctx context.Context, userID int64, b domain.Budget) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO budgets(user_id, category, limit_amount) VALUES($1,$2,$3)
 ON CONFLICT(user_id, category) DO UPDATE SET limit_amount=EXCLUDED.limit_amount`, userID, b.Category, money(b.Limit))
	if err != nil {
		return fmt.Errorf("upsert budget: %w", err)
	}
	return nil
}

func (s *Store) FindBudget(ctx context.Context, userID int64, category string) (domain.Budget, error) {
	b := domain.Budget{Category: category}
	err := s.db.QueryRowContext(ctx, "SELECT (limit_amount*100)::bigint FROM budgets WHERE user_id=$1 AND category=$2 FOR UPDATE", userID, category).Scan(&b.Limit)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Budget{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Budget{}, fmt.Errorf("read budget: %w", err)
	}
	return b, nil
}

func (s *Store) SumByCategory(ctx context.Context, userID int64, category string) (int64, error) {
	var sum int64
	err := s.db.QueryRowContext(ctx, "SELECT (COALESCE(SUM(amount),0)*100)::bigint FROM expenses WHERE user_id=$1 AND category=$2", userID, category).Scan(&sum)
	if err != nil {
		return 0, fmt.Errorf("read spent: %w", err)
	}
	return sum, nil
}

func (s *Store) InsertTransaction(ctx context.Context, userID int64, tx domain.Transaction) (domain.Transaction, error) {
	err := s.db.QueryRowContext(ctx, `INSERT INTO expenses(user_id, amount, category, description, date)
 VALUES($1,$2,$3,$4,$5::date) RETURNING id`, userID, money(tx.Amount), tx.Category, tx.Description, tx.Date).Scan(&tx.ID)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("insert expense: %w", err)
	}
	return tx, nil
}

// money переводит копейки в десятичную строку без float64.
func money(cents int) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

func (s *Store) ListBudgets(ctx context.Context, userID int64) ([]domain.Budget, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT category, (limit_amount*100)::bigint FROM budgets WHERE user_id=$1 ORDER BY category", userID)
	if err != nil {
		return nil, fmt.Errorf("list budgets: %w", err)
	}
	defer rows.Close()
	result := make([]domain.Budget, 0)
	for rows.Next() {
		var b domain.Budget
		if err := rows.Scan(&b.Category, &b.Limit); err != nil {
			return nil, fmt.Errorf("scan budget: %w", err)
		}
		result = append(result, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read budgets: %w", err)
	}
	return result, nil
}

func (s *Store) ListTransactions(ctx context.Context, userID int64) ([]domain.Transaction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, (amount*100)::bigint, category,
        COALESCE(description,''), to_char(date,'YYYY-MM-DD') FROM expenses WHERE user_id=$1
        ORDER BY date DESC, id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list transactions: %w", err)
	}
	return scanTransactions(rows)
}

// ExportTransactions выгружает расходы владельца в хронологическом порядке.
func (s *Store) ExportTransactions(ctx context.Context, userID int64, from, to string) ([]domain.Transaction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, (amount*100)::bigint, category,
        COALESCE(description,''), to_char(date,'YYYY-MM-DD') FROM expenses WHERE user_id=$1
        AND (NULLIF($2::text,'') IS NULL OR date >= NULLIF($2::text,'')::date)
        AND (NULLIF($3::text,'') IS NULL OR date <= NULLIF($3::text,'')::date)
        ORDER BY date, id`, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("export transactions: %w", err)
	}
	return scanTransactions(rows)
}

func scanTransactions(rows *sql.Rows) ([]domain.Transaction, error) {
	defer rows.Close()
	result := make([]domain.Transaction, 0)
	for rows.Next() {
		var tx domain.Transaction
		if err := rows.Scan(&tx.ID, &tx.Amount, &tx.Category, &tx.Description, &tx.Date); err != nil {
			return nil, fmt.Errorf("scan transaction: %w", err)
		}
		result = append(result, tx)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read transactions: %w", err)
	}
	return result, nil
}

// ReportCategories возвращает категории, по которым есть расходы за период.
func (s *Store) ReportCategories(ctx context.Context, userID int64, from, to string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT category FROM expenses
        WHERE user_id = $1 AND date >= $2::date AND date <= $3::date ORDER BY category`, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("query report categories: %w", err)
	}
	defer rows.Close()
	result := make([]string, 0)
	for rows.Next() {
		var category string
		if err := rows.Scan(&category); err != nil {
			return nil, fmt.Errorf("scan report category: %w", err)
		}
		result = append(result, category)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read report categories: %w", err)
	}
	return result, nil
}

// SumByCategoryPeriod считает сумму расходов категории за период в копейках.
func (s *Store) SumByCategoryPeriod(ctx context.Context, userID int64, category, from, to string) (int64, error) {
	var sum int64
	err := s.db.QueryRowContext(ctx, `SELECT (COALESCE(SUM(amount),0)*100)::bigint FROM expenses
        WHERE user_id=$1 AND category=$2 AND date >= $3::date AND date <= $4::date`, userID, category, from, to).Scan(&sum)
	if err != nil {
		return 0, fmt.Errorf("sum category %q: %w", category, err)
	}
	return sum, nil
}

// BudgetLimits возвращает текущие лимиты владельца в копейках.
func (s *Store) BudgetLimits(ctx context.Context, userID int64) (map[string]int64, error) {
	budgets, err := s.ListBudgets(ctx, userID)
	if err != nil {
		return nil, err
	}
	limits := make(map[string]int64, len(budgets))
	for _, b := range budgets {
		limits[b.Category] = int64(b.Limit)
	}
	return limits, nil
}

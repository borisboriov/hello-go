package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

type testStore struct {
	domain.BudgetRepository
	domain.ExpenseRepository
	budget    domain.Budget
	spent     int64
	findErr   error
	sumErr    error
	insertErr error
	saved     []domain.Transaction
	budgets   []domain.Budget
	setErr    error
	listErr   error
	setCalls  int
	listCalls int
}

func (s *testStore) SetBudget(_ context.Context, _ int64, b domain.Budget) error {
	s.setCalls++
	if s.setErr != nil {
		return s.setErr
	}
	s.budgets = []domain.Budget{b}
	return nil
}

func (s *testStore) ListBudgets(context.Context, int64) ([]domain.Budget, error) {
	s.listCalls++
	return s.budgets, s.listErr
}

func (s *testStore) FindBudget(context.Context, int64, string) (domain.Budget, error) {
	return s.budget, s.findErr
}

func (s *testStore) SumByCategory(context.Context, int64, string) (int64, error) {
	return s.spent, s.sumErr
}

func (s *testStore) InsertTransaction(_ context.Context, _ int64, tx domain.Transaction) (domain.Transaction, error) {
	if s.insertErr != nil {
		return domain.Transaction{}, s.insertErr
	}
	tx.ID = len(s.saved) + 1
	s.saved = append(s.saved, tx)
	return tx, nil
}

type testTransactions struct {
	store    *testStore
	versions domain.CacheVersionRepository
	calls    int
	err      error
}

func (t *testTransactions) WithinTransaction(_ context.Context, fn func(domain.Repositories) error) error {
	t.calls++
	if t.err != nil {
		return t.err
	}
	return fn(domain.Repositories{Budgets: t.store, Expenses: t.store, Versions: t.versions})
}

func TestCreateTransaction(t *testing.T) {
	storageErr := errors.New("storage unavailable")
	for _, tt := range []struct {
		name           string
		amount         int
		spent          int64
		findErr        error
		sumErr         error
		insertErr      error
		transactionErr error
		wantErr        error
		invalid        bool
	}{
		{name: "exact limit", amount: 50, spent: 50},
		{name: "exceeded", amount: 51, spent: 50, wantErr: domain.ErrBudgetExceeded},
		{name: "without budget", amount: 200, findErr: domain.ErrNotFound},
		{name: "invalid amount", invalid: true},
		{name: "budget read failed", amount: 1, findErr: storageErr, wantErr: storageErr},
		{name: "sum failed", amount: 1, sumErr: storageErr, wantErr: storageErr},
		{name: "insert failed", amount: 1, insertErr: storageErr, wantErr: storageErr},
		{name: "transaction failed", amount: 1, transactionErr: storageErr, wantErr: storageErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &testStore{budget: domain.Budget{Category: "food", Limit: 100}, spent: tt.spent, findErr: tt.findErr, sumErr: tt.sumErr, insertErr: tt.insertErr}
			transactions := &testTransactions{store: store, err: tt.transactionErr}
			svc := New(domain.Repositories{Budgets: store, Expenses: store}, transactions, nil, nil, nil)
			before := time.Now().UTC().Format(time.DateOnly)
			got, err := svc.CreateTransaction(context.Background(), testOwner, domain.Transaction{Category: "food", Amount: tt.amount})
			if tt.invalid {
				var validation *domain.ValidationError
				if !errors.As(err, &validation) || transactions.calls != 0 {
					t.Fatalf("validation must run before storage: %v, calls=%d", err, transactions.calls)
				}
			} else if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error=%v, want %v", err, tt.wantErr)
			}
			if tt.invalid || tt.wantErr != nil {
				if len(store.saved) != 0 || got != (domain.Transaction{}) {
					t.Fatalf("rejected expense was returned or saved: %+v", got)
				}
				return
			}
			if got.ID != 1 || got.Amount != tt.amount || (got.Date != before && got.Date != time.Now().UTC().Format(time.DateOnly)) {
				t.Fatalf("created expense: %+v", got)
			}
		})
	}
}

// testOwner — владелец данных в тестах с подменёнными репозиториями.
const testOwner int64 = 7

type testReports struct {
	calls  int
	result domain.ReportSummary
	limits map[string]int64
}

func (r *testReports) BudgetLimits(context.Context, int64) (map[string]int64, error) {
	return r.limits, nil
}

func (r *testReports) ReportCategories(context.Context, int64, string, string) ([]string, error) {
	r.calls++
	names := make([]string, 0, len(r.result.Categories))
	for _, c := range r.result.Categories {
		names = append(names, c.Category)
	}
	return names, nil
}

func (r *testReports) SumByCategoryPeriod(_ context.Context, _ int64, category, _, _ string) (int64, error) {
	for _, c := range r.result.Categories {
		if c.Category == category {
			return c.Amount, nil
		}
	}
	return 0, nil
}

type brokenCache struct{}

func (brokenCache) Get(context.Context, string) (domain.ReportSummary, error) {
	return domain.ReportSummary{}, errors.New("cache unavailable")
}

func (brokenCache) Set(context.Context, string, domain.ReportSummary) error {
	return errors.New("cache unavailable")
}

func TestReportWithoutCache(t *testing.T) {
	reports := &testReports{result: domain.ReportSummary{From: "2026-01-01", To: "2026-01-31", Total: 123, Categories: []domain.CategoryTotal{{Category: "food", Amount: 123}}}}
	svc := New(domain.Repositories{Versions: &testVersions{}}, nil, reports, brokenCache{}, nil)
	got, err := svc.GetReportSummary(context.Background(), testOwner, reports.result.From, reports.result.To)
	if err != nil || got.Total != 123 || reports.calls != 1 {
		t.Fatalf("cache failure blocked report: %+v, %v", got, err)
	}
}

func TestInvalidBudgetBeforeStorage(t *testing.T) {
	svc := New(domain.Repositories{}, nil, nil, nil, nil)
	var validation *domain.ValidationError
	if err := svc.SetBudget(context.Background(), testOwner, domain.Budget{Category: "food"}); !errors.As(err, &validation) {
		t.Fatalf("expected validation error: %v", err)
	}
}

type testVersions struct {
	value domain.CacheVersions
	err   error
	calls int
}

func (v *testVersions) CacheVersions(context.Context, int64) (domain.CacheVersions, error) {
	return v.value, nil
}

func (v *testVersions) AdvanceCacheVersions(_ context.Context, _ int64, budgetsChanged bool) error {
	v.calls++
	if v.err != nil {
		return v.err
	}
	v.value.Report++
	if budgetsChanged {
		v.value.Budgets++
	}
	return nil
}

type fakeBudgetCache struct {
	values map[string][]domain.Budget
	getErr error
	sets   int
}

func (c *fakeBudgetCache) Get(_ context.Context, key string) ([]domain.Budget, error) {
	if c.getErr != nil {
		return nil, c.getErr
	}
	value, ok := c.values[key]
	if !ok {
		return nil, domain.ErrCacheMiss
	}
	return value, nil
}

func (c *fakeBudgetCache) Set(_ context.Context, key string, budgets []domain.Budget) error {
	if c.values == nil {
		c.values = make(map[string][]domain.Budget)
	}
	c.sets++
	c.values[key] = budgets
	return nil
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &output
}

func TestListBudgetsCache(t *testing.T) {
	output := captureLog(t)
	store := &testStore{budgets: []domain.Budget{{Category: "food", Limit: 100}}}
	cache := &fakeBudgetCache{}
	svc := New(domain.Repositories{Budgets: store, Versions: &testVersions{}}, nil, nil, nil, cache)

	first, err := svc.ListBudgets(context.Background(), testOwner)
	if err != nil || store.listCalls != 1 || cache.sets != 1 {
		t.Fatalf("miss must read the repository and fill the cache: %v, repo=%d, sets=%d", err, store.listCalls, cache.sets)
	}
	second, err := svc.ListBudgets(context.Background(), testOwner)
	if err != nil || store.listCalls != 1 || !reflect.DeepEqual(first, second) {
		t.Fatalf("hit must not touch the repository: %v, repo=%d, %+v", err, store.listCalls, second)
	}
	for _, line := range []string{"budgets cache miss key=budgets:v2:user:7:rev:0", "budgets cache hit key=budgets:v2:user:7:rev:0"} {
		if !strings.Contains(output.String(), line) {
			t.Fatalf("log must contain %q: %s", line, output)
		}
	}
	if strings.Index(output.String(), "cache miss") > strings.Index(output.String(), "cache hit") {
		t.Fatalf("miss must be logged before hit: %s", output)
	}
}

func TestListBudgetsCachesEmptyList(t *testing.T) {
	store := &testStore{budgets: []domain.Budget{}}
	cache := &fakeBudgetCache{}
	svc := New(domain.Repositories{Budgets: store, Versions: &testVersions{}}, nil, nil, nil, cache)
	for i := 0; i < 2; i++ {
		got, err := svc.ListBudgets(context.Background(), testOwner)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("call %d: empty list must stay [] and not null: %#v, %v", i, got, err)
		}
	}
	if store.listCalls != 1 {
		t.Fatalf("empty list must be served from cache, repo calls=%d", store.listCalls)
	}
}

func TestListBudgetsNullInCacheIsMiss(t *testing.T) {
	store := &testStore{budgets: []domain.Budget{{Category: "food", Limit: 100}}}
	cache := &fakeBudgetCache{values: map[string][]domain.Budget{domain.BudgetsCacheKey(testOwner, 0): nil}}
	svc := New(domain.Repositories{Budgets: store, Versions: &testVersions{}}, nil, nil, nil, cache)
	got, err := svc.ListBudgets(context.Background(), testOwner)
	if err != nil || len(got) != 1 || store.listCalls != 1 {
		t.Fatalf("got %+v, %v, repo=%d", got, err, store.listCalls)
	}
}

func TestListBudgetsBrokenCache(t *testing.T) {
	output := captureLog(t)
	store := &testStore{budgets: []domain.Budget{{Category: "food", Limit: 100}}}
	cache := &fakeBudgetCache{getErr: errors.New("cache unavailable")}
	svc := New(domain.Repositories{Budgets: store, Versions: &testVersions{}}, nil, nil, nil, cache)
	got, err := svc.ListBudgets(context.Background(), testOwner)
	if err != nil || len(got) != 1 || store.listCalls != 1 {
		t.Fatalf("cache failure blocked budgets: %+v, %v", got, err)
	}
	if !strings.Contains(output.String(), "budgets cache read failed") || cache.sets != 0 {
		t.Fatalf("cache failures must be logged: %s", output)
	}
}

func TestListBudgetsStorageErrorIsNotCached(t *testing.T) {
	storageErr := errors.New("storage unavailable")
	store := &testStore{listErr: storageErr}
	cache := &fakeBudgetCache{}
	svc := New(domain.Repositories{Budgets: store, Versions: &testVersions{}}, nil, nil, nil, cache)
	if _, err := svc.ListBudgets(context.Background(), testOwner); !errors.Is(err, storageErr) || cache.sets != 0 {
		t.Fatalf("error=%v, sets=%d", err, cache.sets)
	}
}

func TestSetBudgetAdvancesCacheVersions(t *testing.T) {
	storageErr := errors.New("storage unavailable")
	versionErr := errors.New("version update failed")
	for _, tt := range []struct {
		name      string
		budget    domain.Budget
		setErr    error
		bumpErr   error
		wantErr   error
		wantBumps int
	}{
		{name: "success", budget: domain.Budget{Category: "food", Limit: 100}, wantBumps: 1},
		{name: "invalid budget", budget: domain.Budget{Category: "food"}, wantErr: &domain.ValidationError{}},
		{name: "storage failed", budget: domain.Budget{Category: "food", Limit: 100}, setErr: storageErr, wantErr: storageErr},
		{name: "invalidation failed", budget: domain.Budget{Category: "food", Limit: 100}, bumpErr: versionErr, wantErr: versionErr, wantBumps: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &testStore{setErr: tt.setErr}
			versions := &testVersions{err: tt.bumpErr}
			runner := &testTransactions{store: store, versions: versions}
			before := CacheMetrics.Get("budgets_invalidation_error").String()
			svc := New(domain.Repositories{Budgets: store, Versions: versions}, runner, nil, nil, nil)
			err := svc.SetBudget(context.Background(), testOwner, tt.budget)
			var validation *domain.ValidationError
			switch {
			case errors.As(tt.wantErr, &validation):
				if !errors.As(err, &validation) {
					t.Fatalf("expected validation error: %v", err)
				}
			case !errors.Is(err, tt.wantErr):
				t.Fatalf("error=%v, want %v", err, tt.wantErr)
			}
			if versions.calls != tt.wantBumps {
				t.Fatalf("version updates=%d, want %d", versions.calls, tt.wantBumps)
			}
			if tt.bumpErr != nil && CacheMetrics.Get("budgets_invalidation_error").String() == before {
				t.Fatal("invalidation error not counted")
			}
		})
	}
}

func TestSetBudgetMakesNextListFresh(t *testing.T) {
	store := &testStore{budgets: []domain.Budget{{Category: "food", Limit: 100}}}
	versions := &testVersions{}
	runner := &testTransactions{store: store, versions: versions}
	svc := New(domain.Repositories{Budgets: store, Versions: versions}, runner, nil, nil, &fakeBudgetCache{})
	if _, err := svc.ListBudgets(context.Background(), testOwner); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetBudget(context.Background(), testOwner, domain.Budget{Category: "food", Limit: 200}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.ListBudgets(context.Background(), testOwner)
	if err != nil || !reflect.DeepEqual(got, []domain.Budget{{Category: "food", Limit: 200}}) || store.listCalls != 2 {
		t.Fatalf("list after SetBudget must come from the repository: %+v, %v, repo=%d", got, err, store.listCalls)
	}
}

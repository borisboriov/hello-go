package ledger

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/borisboriov/hello-go/ledger/internal/cache"
	"github.com/borisboriov/hello-go/ledger/internal/domain"
	"github.com/borisboriov/hello-go/ledger/internal/service"
	"github.com/borisboriov/hello-go/ledger/testutil"
)

func TestConcurrentBudgetLimit(t *testing.T) {
	svc, owner := resetLedger(t)
	if err := svc.SetBudget(context.Background(), owner, Budget{Category: "parallel", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	var accepted, rejected atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := svc.AddTransaction(context.Background(), owner, Transaction{Category: "parallel", Amount: 1})
			if err == nil {
				accepted.Add(1)
			} else if errors.Is(err, ErrBudgetExceeded) {
				rejected.Add(1)
			} else {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 10 || rejected.Load() != 10 || len(mustTransactions(t, svc, owner)) != 10 {
		t.Fatalf("accepted=%d rejected=%d", accepted.Load(), rejected.Load())
	}
}

func TestPersistenceAndOrdering(t *testing.T) {
	testutil.Database(t)
	owner := testutil.Owner(t)
	svc, closeFn, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeFn() })
	if err := svc.SetBudget(context.Background(), owner, Budget{Category: "travel", Limit: 12345}); err != nil {
		t.Fatal(err)
	}
	for _, tx := range []Transaction{
		{Amount: 101, Category: "travel", Date: "2026-10-02"},
		{Amount: 202, Category: "travel", Date: "2026-10-01"},
		{Amount: 303, Category: "travel", Date: "2026-10-02"},
	} {
		if err := svc.AddTransaction(context.Background(), owner, tx); err != nil {
			t.Fatal(err)
		}
	}
	before := mustTransactions(t, svc, owner)
	if before[0].ID != 3 || before[1].ID != 1 || before[2].ID != 2 {
		t.Fatalf("order: %+v", before)
	}
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
	svc, closeFn, err = Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := mustTransactions(t, svc, owner); !reflect.DeepEqual(got, before) {
		t.Fatalf("lost transactions: %+v", got)
	}
	if got := mustBudgets(t, svc, owner); len(got) != 1 || got[0].Limit != 12345 {
		t.Fatalf("lost budgets: %+v", got)
	}
}

func TestReportCache(t *testing.T) {
	svc, owner := resetLedger(t)
	ctx := context.Background()
	reportCache, err := cache.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reportCache.Close() })
	from, to := "2041-01-01", "2041-01-31"
	key := domain.ReportCacheKey(owner, 3, from, to)
	for _, tx := range []Transaction{
		{Amount: 101, Category: "a", Date: from},
		{Amount: 202, Category: "b", Date: to},
		{Amount: 999, Category: "a", Date: "2041-02-01"},
	} {
		if err := svc.AddTransaction(context.Background(), owner, tx); err != nil {
			t.Fatal(err)
		}
	}
	first, err := svc.GetReportSummary(ctx, owner, from, to)
	if err != nil {
		t.Fatal(err)
	}
	want := ReportSummary{From: from, To: to, Total: 303, Categories: []CategoryTotal{{Category: "a", Amount: 101}, {Category: "b", Amount: 202}}}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("report=%+v", first)
	}
	ttl, err := reportCache.TTL(ctx, key).Result()
	if err != nil || ttl <= 0 || ttl > 30*time.Second {
		t.Fatalf("ttl=%s err=%v", ttl, err)
	}
	if err := svc.AddTransaction(context.Background(), owner, Transaction{Amount: 1, Category: "a", Date: to}); err != nil {
		t.Fatal(err)
	}
	updated, err := svc.GetReportSummary(ctx, owner, from, to)
	if err != nil || updated.Total != 304 || updated.Categories[0].Amount != 102 {
		t.Fatalf("after new expense: %+v, %v", updated, err)
	}
	key = domain.ReportCacheKey(owner, 4, from, to)
	// После истечения TTL отчёт пересчитывается.
	if err := reportCache.PExpire(ctx, key, time.Millisecond).Err(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	fresh, err := svc.GetReportSummary(ctx, owner, from, to)
	if err != nil || fresh.Total != 304 {
		t.Fatalf("after expiration: %+v, %v", fresh, err)
	}
	if err := reportCache.Set(ctx, key, "{broken", cache.ReportTTL).Err(); err != nil {
		t.Fatal(err)
	}
	fresh, err = svc.GetReportSummary(ctx, owner, from, to)
	if err != nil || fresh.Total != 304 {
		t.Fatalf("corrupt cache fallback: %+v, %v", fresh, err)
	}
}

func TestBudgetsCache(t *testing.T) {
	svc, owner := resetLedger(t)
	ctx := context.Background()
	client, err := cache.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	key := domain.BudgetsCacheKey(owner, 1)
	exists := func() bool {
		n, err := client.Exists(ctx, key).Result()
		if err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	if err := svc.SetBudget(ctx, owner, Budget{Category: "b", Limit: 200}); err != nil {
		t.Fatal(err)
	}
	if exists() {
		t.Fatal("next version should have no cached list yet")
	}
	// Первый вызов — промах: список читается из БД и сохраняется с TTL.
	first, err := svc.ListBudgets(ctx, owner)
	if err != nil || !reflect.DeepEqual(first, []Budget{{Category: "b", Limit: 200}}) {
		t.Fatalf("budgets=%+v, %v", first, err)
	}
	ttl, err := client.TTL(ctx, key).Result()
	if err != nil || ttl <= 0 || ttl > cache.BudgetsTTL {
		t.Fatalf("ttl=%s err=%v", ttl, err)
	}
	// Подмена значения в Redis доказывает, что второй вызов читает кеш, а не БД.
	if err := client.Set(ctx, key, `[{"category":"cached","limit":1}]`, cache.BudgetsTTL).Err(); err != nil {
		t.Fatal(err)
	}
	hit, err := svc.ListBudgets(ctx, owner)
	if err != nil || !reflect.DeepEqual(hit, []Budget{{Category: "cached", Limit: 1}}) {
		t.Fatalf("expected cached value, got %+v, %v", hit, err)
	}
	// Старый ключ остаётся до TTL. Следующее чтение использует новую версию.
	if err := svc.SetBudget(ctx, owner, Budget{Category: "a", Limit: 100}); err != nil {
		t.Fatal(err)
	}
	if !exists() {
		t.Fatal("old version should expire on its own")
	}
	fresh, err := svc.ListBudgets(ctx, owner)
	if err != nil || !reflect.DeepEqual(fresh, []Budget{{Category: "a", Limit: 100}, {Category: "b", Limit: 200}}) {
		t.Fatalf("after SetBudget: %+v, %v", fresh, err)
	}
	key = domain.BudgetsCacheKey(owner, 2)
	// Повреждённое значение и null читаются как отсутствие кеша.
	for _, broken := range []string{"{broken", "null"} {
		if err := client.Set(ctx, key, broken, cache.BudgetsTTL).Err(); err != nil {
			t.Fatal(err)
		}
		got, err := svc.ListBudgets(ctx, owner)
		if err != nil || !reflect.DeepEqual(got, fresh) {
			t.Fatalf("fallback for %q: %+v, %v", broken, got, err)
		}
	}
}

func TestCacheVersionsSharedByLedgers(t *testing.T) {
	reader, owner := resetLedger(t)
	ctx := context.Background()
	const day = "2041-01-21"
	if err := reader.SetBudget(ctx, owner, Budget{Category: "food", Limit: 400}); err != nil {
		t.Fatal(err)
	}
	if err := reader.AddTransaction(ctx, owner, Transaction{Amount: 100, Category: "food", Date: day}); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.GetReportSummary(ctx, owner, day, day); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ListBudgets(ctx, owner); err != nil {
		t.Fatal(err)
	}

	redis, err := cache.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer redis.Close()
	reportKey := domain.ReportCacheKey(owner, 2, day, day)
	budgetsKey := domain.BudgetsCacheKey(owner, 1)
	if count, err := redis.Exists(ctx, reportKey, budgetsKey).Result(); err != nil || count != 2 {
		t.Fatalf("warm cache keys=%d, err=%v", count, err)
	}

	t.Setenv("REDIS_ADDR", "127.0.0.1:0")
	writer, ready, closeFn, err := OpenWithProbe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeFn() })
	if err := ready(ctx); err != nil {
		t.Fatalf("readiness without Redis: %v", err)
	}
	if err := writer.AddTransaction(ctx, owner, Transaction{Amount: 50, Category: "food", Date: day}); err != nil {
		t.Fatal(err)
	}
	if err := writer.SetBudget(ctx, owner, Budget{Category: "food", Limit: 300}); err != nil {
		t.Fatal(err)
	}
	if count, err := redis.Exists(ctx, reportKey, budgetsKey).Result(); err != nil || count != 2 {
		t.Fatalf("previous cache keys=%d, err=%v", count, err)
	}

	for name, svc := range map[string]Service{"reader with Redis": reader, "writer without Redis": writer} {
		report, err := svc.GetReportSummary(ctx, owner, day, day)
		if err != nil || report.Total != 150 || len(report.Categories) != 1 ||
			report.Categories[0].LimitPercent == nil || *report.Categories[0].LimitPercent != 50 {
			t.Fatalf("%s: report=%+v, err=%v", name, report, err)
		}
		budgets, err := svc.ListBudgets(ctx, owner)
		if err != nil || !reflect.DeepEqual(budgets, []Budget{{Category: "food", Limit: 300}}) {
			t.Fatalf("%s: budgets=%+v, err=%v", name, budgets, err)
		}
	}
}

func TestInvalidReportDates(t *testing.T) {
	svc := service.New(domain.Repositories{}, nil, nil, nil, nil)
	for _, dates := range [][2]string{{"", ""}, {"2026-02-30", "2026-03-01"}, {"2026-02-02", "2026-02-01"}} {
		if _, err := svc.GetReportSummary(context.Background(), 1, dates[0], dates[1]); !errors.Is(err, ErrInvalidReportDates) {
			t.Fatalf("dates=%v: %v", dates, err)
		}
	}
}

func TestOpenCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc, closeFn, err := Open(ctx)
	if err == nil || svc != nil || closeFn != nil {
		t.Fatalf("Open canceled context: %v, %v", svc, err)
	}
}

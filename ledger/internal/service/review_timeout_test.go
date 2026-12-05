package service

import (
	"context"
	"testing"
	"time"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

type deadlineCache[T any] struct{ cancel context.CancelFunc }

func (c deadlineCache[T]) Get(context.Context, string) (T, error) {
	var zero T
	return zero, domain.ErrCacheMiss
}

func (c deadlineCache[T]) Set(ctx context.Context, _ string, _ T) error {
	<-ctx.Done()
	c.cancel()
	return ctx.Err()
}

func TestReportReturnedAfterCacheWriteTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reports := &testReports{result: domain.ReportSummary{Categories: []domain.CategoryTotal{{Category: "food", Amount: 123}}}}
	svc := New(domain.Repositories{Versions: &testVersions{}}, nil, reports, deadlineCache[domain.ReportSummary]{cancel}, nil)
	got, err := svc.GetReportSummary(ctx, testOwner, "2026-01-01", "2026-01-31")
	if ctx.Err() != context.Canceled || err != nil || got.Total != 123 {
		t.Fatalf("ctx=%v, report=%+v, err=%v", ctx.Err(), got, err)
	}
}

func TestBudgetsReturnedAfterCacheWriteTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	store := &testStore{budgets: []domain.Budget{{Category: "food", Limit: 100}}}
	svc := New(domain.Repositories{Budgets: store, Versions: &testVersions{}}, nil, nil, nil, deadlineCache[[]domain.Budget]{cancel})
	got, err := svc.ListBudgets(ctx, testOwner)
	if ctx.Err() != context.Canceled || err != nil || len(got) != 1 || got[0].Limit != 100 {
		t.Fatalf("ctx=%v, budgets=%+v, err=%v", ctx.Err(), got, err)
	}
}

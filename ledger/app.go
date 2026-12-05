package ledger

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/borisboriov/hello-go/ledger/internal/cache"
	"github.com/borisboriov/hello-go/ledger/internal/db"
	"github.com/borisboriov/hello-go/ledger/internal/domain"
	"github.com/borisboriov/hello-go/ledger/internal/repository/pg"
	"github.com/borisboriov/hello-go/ledger/internal/service"
)

// Open собирает сервис. Миграции применяются отдельно до запуска приложения.
func Open(ctx context.Context) (Service, func() error, error) {
	svc, _, closeFn, err := OpenWithProbe(ctx)
	return svc, closeFn, err
}

// OpenWithProbe also exposes a live readiness check for PostgreSQL.
func OpenWithProbe(ctx context.Context) (Service, func(context.Context) error, func() error, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	connection, err := db.Open(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	var reports domain.ReportCache
	var budgets domain.BudgetCache
	client, err := cache.Open()
	if err != nil {
		log.Printf("Ledger: warning: Redis cache disabled: %v", err)
	} else {
		reports = cache.NewReports(client)
		budgets = cache.NewBudgets(client)
		pingCtx, cancelPing := context.WithTimeout(ctx, cache.Timeout)
		err := client.Ping(pingCtx).Err()
		cancelPing()
		if err != nil {
			log.Printf("Ledger: warning: Redis unavailable at startup: %v", err)
		} else {
			options := client.Options()
			log.Printf("Ledger: connected to Redis (addr=%s db=%d)", options.Addr, options.DB)
		}
	}
	store := pg.New(connection)
	repos := domain.Repositories{Budgets: store, Expenses: store, Versions: store}
	svc := service.New(repos, pg.NewTransactions(connection), store, reports, budgets).WithExport(store)
	closeFn := sync.OnceValue(func() error {
		if client != nil {
			return errors.Join(client.Close(), connection.Close())
		}
		return connection.Close()
	})
	log.Println("Ledger: connected to PostgreSQL (pool: open=10 idle=5)")
	return svc, connection.PingContext, closeFn, nil
}

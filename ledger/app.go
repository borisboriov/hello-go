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

// OpenWithProbe also exposes a live readiness check for both stores.
func OpenWithProbe(ctx context.Context) (Service, func(context.Context) error, func() error, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	connection, err := db.Open(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	client, err := cache.Open(ctx)
	if err != nil {
		connection.Close()
		return nil, nil, nil, err
	}
	store := pg.New(connection)
	svc := service.New(domain.Repositories{Budgets: store, Expenses: store}, pg.NewTransactions(connection), store, cache.NewReports(client), cache.NewBudgets(client)).WithExport(store)
	closeFn := sync.OnceValue(func() error { return errors.Join(client.Close(), connection.Close()) })
	log.Println("Ledger: connected to PostgreSQL (pool: open=10 idle=5)")
	options := client.Options()
	log.Printf("Ledger: connected to Redis (addr=%s db=%d)", options.Addr, options.DB)
	probe := func(ctx context.Context) error {
		if err := connection.PingContext(ctx); err != nil {
			return err
		}
		return client.Ping(ctx).Err()
	}
	return svc, probe, closeFn, nil
}

package service

import (
	"context"
	"errors"
	"expvar"
	"fmt"
	"log"
	"time"

	"github.com/borisboriov/hello-go/ledger/internal/cache"
	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

var CacheMetrics = new(expvar.Map).Init()

func init() {
	for _, name := range []string{"report", "budgets"} {
		for _, suffix := range []string{"hit", "miss", "error", "invalidation_error"} {
			CacheMetrics.Add(name+"_"+suffix, 0)
		}
	}
}

type valueCache[T any] interface {
	Get(context.Context, string) (T, error)
	Set(context.Context, string, T) error
}

func readThrough[T any](ctx context.Context, versions domain.CacheVersionRepository, userID int64, name string,
	cacheKey func(domain.CacheVersions) string, values valueCache[T], load func() (T, error), valid func(T) bool) (T, error) {
	if !cacheTimeAvailable(ctx) {
		return load()
	}
	version, err := versions.CacheVersions(ctx, userID)
	if err != nil {
		CacheMetrics.Add(name+"_error", 1)
		log.Printf("%s cache version read failed: %v", name, err)
		return load()
	}

	key := cacheKey(version)
	readCtx, cancelRead := context.WithTimeout(ctx, cache.Timeout)
	value, err := values.Get(readCtx, key)
	cancelRead()
	switch {
	case err == nil && valid(value):
		CacheMetrics.Add(name+"_hit", 1)
		log.Printf("%s cache hit key=%s", name, key)
		return value, nil
	case err != nil && !errors.Is(err, domain.ErrCacheMiss):
		CacheMetrics.Add(name+"_error", 1)
		log.Printf("%s cache read failed key=%s: %v", name, key, err)
		return load()
	case err == nil:
		CacheMetrics.Add(name+"_error", 1)
		log.Printf("%s cache invalid value key=%s", name, key)
	}

	CacheMetrics.Add(name+"_miss", 1)
	log.Printf("%s cache miss key=%s", name, key)
	value, err = load()
	if err != nil || !cacheTimeAvailable(ctx) {
		return value, err
	}
	writeCtx, cancelWrite := context.WithTimeout(ctx, cache.Timeout)
	defer cancelWrite()
	// Пишем под версией, прочитанной до расчёта. Параллельная транзакция могла её сменить.
	if err := values.Set(writeCtx, key, value); err != nil {
		CacheMetrics.Add(name+"_error", 1)
		log.Printf("%s cache write failed key=%s: %v", name, key, err)
	}
	return value, nil
}

func cacheTimeAvailable(ctx context.Context) bool {
	deadline, ok := ctx.Deadline()
	return ctx.Err() == nil && (!ok || time.Until(deadline) > 2*cache.Timeout)
}

func advanceCacheVersions(ctx context.Context, versions domain.CacheVersionRepository, userID int64, budgetsChanged bool) error {
	if versions == nil {
		return nil
	}
	if err := versions.AdvanceCacheVersions(ctx, userID, budgetsChanged); err != nil {
		CacheMetrics.Add("report_invalidation_error", 1)
		if budgetsChanged {
			CacheMetrics.Add("budgets_invalidation_error", 1)
		}
		return fmt.Errorf("advance cache versions: %w", err)
	}
	return nil
}

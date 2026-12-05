package cache

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const Timeout = 50 * time.Millisecond

func Open() (*redis.Client, error) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	number := 0
	if value := os.Getenv("REDIS_DB"); value != "" {
		var err error
		number, err = strconv.Atoi(value)
		if err != nil || number < 0 {
			return nil, fmt.Errorf("REDIS_DB must be a non-negative integer")
		}
	}
	return redis.NewClient(&redis.Options{
		Addr: addr, DB: number, Password: os.Getenv("REDIS_PASSWORD"),
		DialTimeout: Timeout, ReadTimeout: Timeout, WriteTimeout: Timeout, PoolTimeout: Timeout,
		MaxRetries: -1, DialerRetries: 1, ContextTimeoutEnabled: true,
	}), nil
}

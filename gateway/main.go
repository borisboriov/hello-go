package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/borisboriov/hello-go/gateway/internal/api"
	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/emptypb"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	target := os.Getenv("LEDGER_ADDR")
	if target == "" {
		target = "localhost:50051"
	}
	conn, err := grpc.NewClient("passthrough:///"+target, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(1<<31-1)))
	if err != nil {
		return err
	}
	defer conn.Close()
	service := pb.NewLedgerServiceClient(conn)
	startup, err := duration("STARTUP_TIMEOUT", 30*time.Second)
	if err != nil {
		return err
	}
	shutdown, err := duration("SHUTDOWN_TIMEOUT", 10*time.Second)
	if err != nil {
		return err
	}
	check, cancel := context.WithTimeout(ctx, startup)
	defer cancel()
	if _, err := service.Ready(check, &emptypb.Empty{}, grpc.WaitForReady(true)); err != nil {
		return fmt.Errorf("connect to Ledger %s: %w", target, err)
	}
	log.Printf("Gateway connected to Ledger %s", target)
	addr := os.Getenv("GATEWAY_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	server := &http.Server{Addr: addr, Handler: api.NewHandler(service)}
	for _, setting := range []struct {
		key      string
		fallback time.Duration
		target   *time.Duration
	}{
		{"HTTP_READ_HEADER_TIMEOUT", 5 * time.Second, &server.ReadHeaderTimeout},
		{"HTTP_READ_TIMEOUT", 10 * time.Second, &server.ReadTimeout},
		{"HTTP_WRITE_TIMEOUT", 10 * time.Second, &server.WriteTimeout},
		{"HTTP_IDLE_TIMEOUT", 60 * time.Second, &server.IdleTimeout},
	} {
		value, err := duration(setting.key, setting.fallback)
		if err != nil {
			return err
		}
		*setting.target = value
	}
	serverErrors := make(chan error, 1)
	go func() {
		log.Printf("Gateway service started on %s", addr)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErrors:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), shutdown)
		defer cancel()
		return server.Shutdown(drain)
	}
}

func duration(key string, fallback time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return d, nil
}

package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/borisboriov/hello-go/ledger"
	"github.com/borisboriov/hello-go/ledger/internal/rpc"
	pb "github.com/borisboriov/hello-go/ledger/ledger/v1"
	"google.golang.org/grpc"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	timeout := 10 * time.Second
	if v := os.Getenv("SHUTDOWN_TIMEOUT"); v != "" {
		var err error
		timeout, err = time.ParseDuration(v)
		if err != nil || timeout <= 0 {
			return errors.New("invalid SHUTDOWN_TIMEOUT")
		}
	}
	service, probe, closeFn, err := ledger.OpenWithProbe(ctx)
	if err != nil {
		return err
	}
	defer closeFn()
	port := os.Getenv("LEDGER_PORT")
	if port == "" {
		port = "50051"
	}
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return err
	}
	server := grpc.NewServer(grpc.UnaryInterceptor(rpc.OwnerInterceptor))
	pb.RegisterLedgerServiceServer(server, &rpc.Server{Service: service, Probe: probe})
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	log.Printf("Ledger gRPC listening on %s", ln.Addr())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	timer := time.AfterFunc(timeout, server.Stop)
	defer timer.Stop()
	server.GracefulStop()
	return <-done
}

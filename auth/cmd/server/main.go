// Command server запускает gRPC-сервис регистрации и входа.
package main

import (
	"context"
	"database/sql"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	pb "github.com/borisboriov/hello-go/auth/auth/v1"
	"github.com/borisboriov/hello-go/auth/internal/config"
	"github.com/borisboriov/hello-go/auth/internal/rpc"
	"github.com/borisboriov/hello-go/auth/internal/service"
	"github.com/borisboriov/hello-go/auth/internal/store"
	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/bcrypt"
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
	secret, err := config.Secret()
	if err != nil {
		return err
	}
	ttl, err := config.Duration("JWT_TTL", 12*time.Hour)
	if err != nil {
		return err
	}
	shutdown, err := config.Duration("SHUTDOWN_TIMEOUT", 10*time.Second)
	if err != nil {
		return err
	}
	database, err := sql.Open("pgx", config.DSN())
	if err != nil {
		return err
	}
	defer database.Close()
	database.SetMaxOpenConns(5)
	ping, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := database.PingContext(ping); err != nil {
		return err
	}
	log.Println("Auth: connected to PostgreSQL")
	svc, err := service.New(store.New(database), secret, ttl, bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	port := os.Getenv("AUTH_PORT")
	if port == "" {
		port = "50052"
	}
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	pb.RegisterAuthServiceServer(server, &rpc.Server{Service: svc, Probe: database.PingContext})
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	log.Printf("Auth gRPC listening on %s (token TTL %s)", ln.Addr(), ttl)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	timer := time.AfterFunc(shutdown, server.Stop)
	defer timer.Stop()
	server.GracefulStop()
	return <-done
}

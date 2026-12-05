package api

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
	"github.com/borisboriov/hello-go/ledger/testutil"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Each integration test runs the real Ledger with its own PostgreSQL schema.
var ledgerBinary string

func TestMain(m *testing.M) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "gateway-test-")
	if err != nil {
		panic(err)
	}
	ledgerBinary = filepath.Join(dir, "ledger")
	cmd := exec.Command("go", "build", "-o", ledgerBinary, "./cmd/server")
	cmd.Dir = "../../../ledger"
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.RemoveAll(dir)
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func setupService(t *testing.T) (pb.LedgerServiceClient, func() error) {
	t.Helper()
	testutil.Database(t)
	registerOwner(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, ledgerBinary)
	cmd.Env = append(os.Environ(), "LEDGER_PORT=0", "LEDGER_METRICS_PORT=0")
	logs, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	closed := sync.OnceValue(func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return err
		}
		return cmd.Wait()
	})
	t.Cleanup(func() { _ = closed() })
	addr := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(logs)
		for scanner.Scan() {
			if _, value, ok := strings.Cut(scanner.Text(), "Ledger gRPC listening on "); ok {
				addr <- value
			}
		}
		close(addr)
	}()
	var target string
	select {
	case target = <-addr:
	case <-time.After(15 * time.Second):
		cancel()
		t.Fatal("ledger startup timed out")
	}
	_, port, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatal(fmt.Errorf("ledger startup: %w", err))
	}
	conn, err := grpc.NewClient(net.JoinHostPort("127.0.0.1", port), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return pb.NewLedgerServiceClient(conn), closed
}

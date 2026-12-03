package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/borisboriov/hello-go/auth/internal/service"
	"github.com/borisboriov/hello-go/auth/migrations"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// database создаёт отдельную схему и применяет миграции Auth.
func database(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	schema := fmt.Sprintf("auth_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		raw, err := migrations.Files.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(strings.Split(string(raw), "-- +goose Down")[0]); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestStoreCreatesAndFindsUsers(t *testing.T) {
	db := database(t)
	store := New(db)
	ctx := context.Background()
	first, err := store.CreateUser(ctx, "a@example.com", "hash-a")
	if err != nil || first.ID <= 0 {
		t.Fatalf("user=%+v err=%v", first, err)
	}
	if _, err := store.CreateUser(ctx, "a@example.com", "hash-b"); !errors.Is(err, service.ErrEmailTaken) {
		t.Fatalf("duplicate: %v", err)
	}
	user, hash, err := store.FindByEmail(ctx, "a@example.com")
	if err != nil || user != first || hash != "hash-a" {
		t.Fatalf("user=%+v hash=%q err=%v", user, hash, err)
	}
	if _, _, err := store.FindByEmail(ctx, "b@example.com"); !errors.Is(err, service.ErrUserNotFound) {
		t.Fatalf("missing: %v", err)
	}
	var stored string
	if err := db.QueryRow("SELECT password_hash FROM users WHERE id=$1", first.ID).Scan(&stored); err != nil || stored != "hash-a" {
		t.Fatalf("row: %q %v", stored, err)
	}
}

func TestEndToEndRegisterLogin(t *testing.T) {
	svc, err := service.New(New(database(t)), []byte("integration-secret-integration-0123"), time.Hour, 4)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := svc.Register(ctx, "student@example.com", "password1"); err != nil {
		t.Fatal(err)
	}
	if token, err := svc.Login(ctx, "student@example.com", "password1"); err != nil || token.Value == "" {
		t.Fatalf("login: %+v %v", token, err)
	}
	if _, err := svc.Login(ctx, "student@example.com", "wrong-password"); !errors.Is(err, service.ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
}

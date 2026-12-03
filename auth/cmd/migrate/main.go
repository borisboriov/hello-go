// Command migrate applies embedded Auth migrations to the configured database.
package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	"time"

	"github.com/borisboriov/hello-go/auth/internal/config"
	"github.com/borisboriov/hello-go/auth/migrations"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "up" && os.Args[1] != "down") {
		log.Fatal("usage: migrate up|down")
	}
	database, err := sql.Open("pgx", config.DSN())
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()
	goose.SetBaseFS(migrations.Files)
	goose.SetTableName(migrations.TableName)
	if err := goose.SetDialect("postgres"); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := goose.RunContext(ctx, os.Args[1], database, "."); err != nil {
		log.Fatal(err)
	}
}

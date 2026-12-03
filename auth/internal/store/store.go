// Package store хранит учётные записи в PostgreSQL.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/borisboriov/hello-go/auth/internal/service"
	"github.com/jackc/pgx/v5/pgconn"
)

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

var _ service.Users = (*Store)(nil)

func (s *Store) CreateUser(ctx context.Context, email, passwordHash string) (service.User, error) {
	user := service.User{Email: email}
	err := s.db.QueryRowContext(ctx, `INSERT INTO users(email, password_hash) VALUES($1, $2) RETURNING id`,
		email, passwordHash).Scan(&user.ID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return service.User{}, service.ErrEmailTaken
	}
	if err != nil {
		return service.User{}, fmt.Errorf("insert user: %w", err)
	}
	return user, nil
}

func (s *Store) FindByEmail(ctx context.Context, email string) (service.User, string, error) {
	user := service.User{Email: email}
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE email=$1`, email).Scan(&user.ID, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return service.User{}, "", service.ErrUserNotFound
	}
	if err != nil {
		return service.User{}, "", fmt.Errorf("find user: %w", err)
	}
	return user, hash, nil
}

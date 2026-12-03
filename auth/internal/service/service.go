// Package service регистрирует пользователей и выдаёт JWT доступа.
package service

import (
	"context"
	"errors"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// Issuer записывается в iss и проверяется Gateway.
const Issuer = "cashapp-auth"

var (
	ErrEmailTaken         = errors.New("user already exists")
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidCredentials = errors.New("invalid email or password")
)

// ValidationError отличает неверные входные данные от сбоев хранения.
type ValidationError struct{ Err error }

func (e *ValidationError) Error() string { return e.Err.Error() }
func (e *ValidationError) Unwrap() error { return e.Err }

type User struct {
	ID    int64
	Email string
}

type Users interface {
	CreateUser(ctx context.Context, email, passwordHash string) (User, error)
	// FindByEmail возвращает пользователя и bcrypt-хеш его пароля.
	FindByEmail(ctx context.Context, email string) (User, string, error)
}

type Token struct {
	Value     string
	ExpiresAt time.Time
}

type Service struct {
	users  Users
	secret []byte
	ttl    time.Duration
	cost   int
	now    func() time.Time
	// dummyHash выравнивает время ответа для несуществующего email.
	dummyHash []byte
}

func New(users Users, secret []byte, ttl time.Duration, cost int) (*Service, error) {
	dummy, err := bcrypt.GenerateFromPassword([]byte("timing-equalizer"), cost)
	if err != nil {
		return nil, err
	}
	return &Service{users: users, secret: secret, ttl: ttl, cost: cost, now: time.Now, dummyHash: dummy}, nil
}

func normalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return "", &ValidationError{Err: errors.New("email must be a valid address")}
	}
	return email, nil
}

func checkPassword(password string) error {
	// bcrypt учитывает только первые 72 байта, длинный пароль отклоняется явно.
	if utf8.RuneCountInString(password) < 8 || len(password) > 72 {
		return &ValidationError{Err: errors.New("password must have at least 8 characters and at most 72 bytes")}
	}
	return nil
}

func (s *Service) Register(ctx context.Context, email, password string) (User, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	if err := checkPassword(password); err != nil {
		return User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.cost)
	if err != nil {
		return User{}, err
	}
	return s.users.CreateUser(ctx, email, string(hash))
}

func (s *Service) Login(ctx context.Context, email, password string) (Token, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return Token{}, ErrInvalidCredentials
	}
	user, hash, err := s.users.FindByEmail(ctx, email)
	if errors.Is(err, ErrUserNotFound) {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return Token{}, ErrInvalidCredentials
	}
	if err != nil {
		return Token{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return Token{}, ErrInvalidCredentials
	}
	return s.issue(user.ID)
}

// issue подписывает HS256-токен: sub — идентификатор пользователя, exp — срок действия.
func (s *Service) issue(userID int64) (Token, error) {
	now := s.now()
	expires := now.Add(s.ttl)
	claims := jwt.RegisteredClaims{
		Subject:   strconv.FormatInt(userID, 10),
		Issuer:    Issuer,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(expires),
	}
	value, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
	if err != nil {
		return Token{}, err
	}
	return Token{Value: value, ExpiresAt: expires.Truncate(time.Second)}, nil
}

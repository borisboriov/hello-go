package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const secret = "unit-test-secret-unit-test-secret-0123"

type memoryUsers struct {
	mu     sync.Mutex
	byMail map[string]string
	ids    map[string]int64
	err    error
}

func newMemoryUsers() *memoryUsers {
	return &memoryUsers{byMail: map[string]string{}, ids: map[string]int64{}}
}

func (m *memoryUsers) CreateUser(_ context.Context, email, hash string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return User{}, m.err
	}
	if _, ok := m.byMail[email]; ok {
		return User{}, ErrEmailTaken
	}
	m.byMail[email] = hash
	m.ids[email] = int64(len(m.ids) + 1)
	return User{ID: m.ids[email], Email: email}, nil
}

func (m *memoryUsers) FindByEmail(_ context.Context, email string) (User, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return User{}, "", m.err
	}
	hash, ok := m.byMail[email]
	if !ok {
		return User{}, "", ErrUserNotFound
	}
	return User{ID: m.ids[email], Email: email}, hash, nil
}

func newService(t *testing.T, users Users) *Service {
	t.Helper()
	svc, err := New(users, []byte(secret), time.Hour, bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestRegisterValidation(t *testing.T) {
	for _, tt := range []struct {
		name, email, password string
		wantEmail             string
		invalid               bool
	}{
		{name: "ok", email: "Student@Example.com ", password: "password1", wantEmail: "student@example.com"},
		{name: "unicode password", email: "u@example.com", password: "пароль12", wantEmail: "u@example.com"},
		{name: "empty email", email: "", password: "password1", invalid: true},
		{name: "no at", email: "student", password: "password1", invalid: true},
		{name: "display name", email: "Student <s@example.com>", password: "password1", invalid: true},
		{name: "short password", email: "s@example.com", password: "short", invalid: true},
		{name: "too long password", email: "s@example.com", password: strings.Repeat("x", 73), invalid: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			users := newMemoryUsers()
			user, err := newService(t, users).Register(context.Background(), tt.email, tt.password)
			var validation *ValidationError
			if tt.invalid {
				if !errors.As(err, &validation) || len(users.byMail) != 0 {
					t.Fatalf("err=%v users=%v", err, users.byMail)
				}
				return
			}
			if err != nil || user.Email != tt.wantEmail || user.ID != 1 {
				t.Fatalf("user=%+v err=%v", user, err)
			}
			hash := users.byMail[tt.wantEmail]
			if hash == tt.password || bcrypt.CompareHashAndPassword([]byte(hash), []byte(tt.password)) != nil {
				t.Fatal("password must be stored as bcrypt hash")
			}
		})
	}
}

func TestRegisterDuplicate(t *testing.T) {
	svc := newService(t, newMemoryUsers())
	if _, err := svc.Register(context.Background(), "a@example.com", "password1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Register(context.Background(), "A@example.com", "password2"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("err=%v", err)
	}
}

func TestLogin(t *testing.T) {
	users := newMemoryUsers()
	svc := newService(t, users)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	user, err := svc.Register(context.Background(), "a@example.com", "password1")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, email, password string
		ok                    bool
	}{
		{"ok", "a@example.com", "password1", true},
		{"case insensitive email", "A@EXAMPLE.COM", "password1", true},
		{"wrong password", "a@example.com", "password2", false},
		{"unknown email", "b@example.com", "password1", false},
		{"invalid email", "nope", "password1", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token, err := svc.Login(context.Background(), tt.email, tt.password)
			if !tt.ok {
				if !errors.Is(err, ErrInvalidCredentials) || token.Value != "" {
					t.Fatalf("token=%+v err=%v", token, err)
				}
				return
			}
			if err != nil || !token.ExpiresAt.Equal(now.Add(time.Hour)) {
				t.Fatalf("token=%+v err=%v", token, err)
			}
			var claims jwt.RegisteredClaims
			parsed, err := jwt.ParseWithClaims(token.Value, &claims, func(*jwt.Token) (any, error) { return []byte(secret), nil },
				jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(func() time.Time { return now }))
			if err != nil || !parsed.Valid {
				t.Fatal(err)
			}
			if claims.Subject != strconv.FormatInt(user.ID, 10) || claims.Issuer != Issuer || !claims.ExpiresAt.Equal(now.Add(time.Hour)) {
				t.Fatalf("claims=%+v", claims)
			}
		})
	}
}

func TestLoginStorageError(t *testing.T) {
	users := newMemoryUsers()
	users.err = errors.New("db down")
	if _, err := newService(t, users).Login(context.Background(), "a@example.com", "password1"); err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("storage error must not look like bad credentials: %v", err)
	}
}

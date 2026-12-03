package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	authpb "github.com/borisboriov/hello-go/gateway/auth/v1"
	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
	"github.com/borisboriov/hello-go/ledger/testutil"
	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

const testSecret = "test-secret-for-gateway-unit-tests-0123456789"

// stubOwner — владелец в тестах с подменённым Ledger.
const stubOwner int64 = 42

func testVerifier(t *testing.T) *Verifier {
	t.Helper()
	v, err := NewVerifier([]byte(testSecret))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func signToken(t *testing.T, method jwt.SigningMethod, key any, claims jwt.Claims) string {
	t.Helper()
	token, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func validClaims(owner int64) jwt.RegisteredClaims {
	return jwt.RegisteredClaims{
		Subject:   strconv.FormatInt(owner, 10),
		Issuer:    TokenIssuer,
		IssuedAt:  jwt.NewNumericDate(time.Now()),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
}

var owners sync.Map

// ownerFor возвращает владельца теста. setupService регистрирует уникального
// владельца для настоящего Ledger, чтобы ключи Redis разных тестов не пересекались;
// тесты с подменённым Ledger используют stubOwner.
func ownerFor(t *testing.T) int64 {
	t.Helper()
	if owner, ok := owners.Load(t); ok {
		return owner.(int64)
	}
	return stubOwner
}

func registerOwner(t *testing.T) {
	t.Helper()
	owners.Store(t, testutil.Owner(t))
	t.Cleanup(func() { owners.Delete(t) })
}

// rawRequest выполняет запрос без проверки JSON-ответа (например, для CSV).
func rawRequest(t *testing.T, handler http.Handler, method, path string, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	if w.Code != wantStatus {
		t.Fatalf("%s %s: status=%d, want %d, body=%s", method, path, w.Code, wantStatus, w.Body)
	}
	return w
}

// testHandler подставляет действительный токен владельца теста, если запрос
// пришёл без Authorization. Проверки авторизации вызывают New напрямую.
func testHandler(t *testing.T, service pb.LedgerServiceClient) http.Handler {
	t.Helper()
	return testHandlerWithTimeout(t, service, 0)
}

func testHandlerWithTimeout(t *testing.T, service pb.LedgerServiceClient, timeout time.Duration) http.Handler {
	t.Helper()
	token := "Bearer " + signToken(t, jwt.SigningMethodHS256, []byte(testSecret), validClaims(ownerFor(t)))
	handler := New(Config{Ledger: service, Auth: readyAuth{}, Tokens: testVerifier(t), Timeout: timeout})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			r.Header.Set("Authorization", token)
		}
		handler.ServeHTTP(w, r)
	})
}

// readyAuth — Auth, который только сообщает о готовности.
type readyAuth struct{ authpb.AuthServiceClient }

func (readyAuth) Ready(context.Context, *emptypb.Empty, ...grpc.CallOption) (*emptypb.Empty, error) {
	return &emptypb.Empty{}, nil
}

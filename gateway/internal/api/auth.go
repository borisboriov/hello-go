package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	authpb "github.com/borisboriov/hello-go/gateway/auth/v1"
	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// TokenIssuer должен совпадать со значением iss, которое подписывает Auth.
const TokenIssuer = "cashapp-auth"

// OwnerMetadataKey — метаданные gRPC, по которым Ledger определяет владельца данных.
const OwnerMetadataKey = "x-user-id"

// MinSecretLength — минимальная длина ключа HS256 в байтах.
const MinSecretLength = 32

var (
	errMissingToken = errors.New("missing bearer token")
	errExpiredToken = errors.New("token expired")
	errInvalidToken = errors.New("invalid token")
)

// Verifier проверяет подпись HS256, алгоритм, издателя и обязательный срок действия.
type Verifier struct {
	secret []byte
	parser *jwt.Parser
}

func NewVerifier(secret []byte) (*Verifier, error) {
	if len(secret) < MinSecretLength {
		return nil, fmt.Errorf("JWT_SECRET must be at least %d bytes", MinSecretLength)
	}
	return &Verifier{
		secret: secret,
		parser: jwt.NewParser(
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithExpirationRequired(),
			jwt.WithIssuer(TokenIssuer),
		),
	}, nil
}

// Verify возвращает идентификатор пользователя из sub действительного токена.
func (v *Verifier) Verify(raw string) (int64, error) {
	var claims jwt.RegisteredClaims
	_, err := v.parser.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return v.secret, nil })
	if errors.Is(err, jwt.ErrTokenExpired) {
		return 0, errExpiredToken
	}
	if err != nil {
		return 0, errInvalidToken
	}
	id, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || id <= 0 {
		return 0, errInvalidToken
	}
	return id, nil
}

// publicPaths доступны без токена. Остальные пути /api/ закрыты по умолчанию,
// поэтому новый финансовый маршрут не окажется открытым случайно.
var publicPaths = map[string]bool{
	"/api/auth/register": true,
	"/api/auth/login":    true,
}

// RequireAuth проверяет Bearer-токен и передаёт владельца в Ledger через
// метаданные gRPC. Идентификатор берётся только из проверенного токена.
func RequireAuth(tokens *Verifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/api/") || publicPaths[r.URL.Path] {
				next.ServeHTTP(w, r)
				return
			}
			id, err := authenticate(tokens, r.Header.Get("Authorization"))
			if err != nil {
				w.Header().Set("WWW-Authenticate", `Bearer realm="cashapp"`)
				writeError(w, http.StatusUnauthorized, err.Error())
				return
			}
			ctx := metadata.AppendToOutgoingContext(r.Context(), OwnerMetadataKey, strconv.FormatInt(id, 10))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func authenticate(tokens *Verifier, header string) (int64, error) {
	scheme, raw, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(raw) == "" {
		return 0, errMissingToken
	}
	if tokens == nil {
		return 0, errInvalidToken
	}
	return tokens.Verify(strings.TrimSpace(raw))
}

type credentialsRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type userResponse struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
	ExpiresAt   int64  `json:"expires_at"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var request credentialsRequest
	if err := decodeJSON(w, r, &request, "object"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	user, err := h.auth.Register(r.Context(), &authpb.Credentials{Email: request.Email, Password: request.Password})
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, userResponse{ID: user.Id, Email: user.Email})
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var request credentialsRequest
	if err := decodeJSON(w, r, &request, "object"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token, err := h.auth.Login(r.Context(), &authpb.Credentials{Email: request.Email, Password: request.Password})
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tokenResponse{AccessToken: token.AccessToken, TokenType: token.TokenType, ExpiresIn: token.ExpiresIn, ExpiresAt: token.ExpiresAt})
}

func writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	code, message := authErrorResponse(r, err)
	writeError(w, code, message)
}

func authErrorResponse(r *http.Request, err error) (int, string) {
	if requestAborted(r, err) || errors.Is(err, context.DeadlineExceeded) {
		return TimeoutStatus, "request timeout or canceled"
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest, status.Convert(err).Message()
	case codes.AlreadyExists:
		return http.StatusConflict, "user already exists"
	case codes.Unauthenticated:
		return http.StatusUnauthorized, "invalid email or password"
	case codes.Canceled, codes.DeadlineExceeded:
		return TimeoutStatus, "request timeout or canceled"
	}
	log.Printf("auth error: %v", err)
	return http.StatusInternalServerError, "internal server error"
}

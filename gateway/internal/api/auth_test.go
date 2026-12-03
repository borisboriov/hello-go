package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authpb "github.com/borisboriov/hello-go/gateway/auth/v1"
	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// recordingLedger отвечает на любой финансовый вызов и запоминает владельца из метаданных.
type recordingLedger struct {
	pb.LedgerServiceClient
	calls  int
	owners []string
}

func (l *recordingLedger) record(ctx context.Context) {
	l.calls++
	md, _ := metadata.FromOutgoingContext(ctx)
	l.owners = append(l.owners, strings.Join(md.Get(OwnerMetadataKey), ","))
}

func (l *recordingLedger) AddTransaction(ctx context.Context, r *pb.CreateTransactionRequest, _ ...grpc.CallOption) (*pb.Transaction, error) {
	l.record(ctx)
	return r.Transaction, nil
}
func (l *recordingLedger) ListTransactions(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*pb.ListTransactionsResponse, error) {
	l.record(ctx)
	return &pb.ListTransactionsResponse{}, nil
}
func (l *recordingLedger) SetBudget(ctx context.Context, r *pb.CreateBudgetRequest, _ ...grpc.CallOption) (*pb.Budget, error) {
	l.record(ctx)
	return r.Budget, nil
}
func (l *recordingLedger) ListBudgets(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*pb.ListBudgetsResponse, error) {
	l.record(ctx)
	return &pb.ListBudgetsResponse{}, nil
}
func (l *recordingLedger) GetReportSummary(ctx context.Context, r *pb.ReportSummaryRequest, _ ...grpc.CallOption) (*pb.ReportSummaryResponse, error) {
	l.record(ctx)
	return &pb.ReportSummaryResponse{From: r.From, To: r.To}, nil
}
func (l *recordingLedger) ImportTransactions(ctx context.Context, _ *pb.ImportRequest, _ ...grpc.CallOption) (*pb.ImportResponse, error) {
	l.record(ctx)
	return &pb.ImportResponse{}, nil
}
func (l *recordingLedger) ImportTransactionsCSV(ctx context.Context, _ *pb.ImportCSVRequest, _ ...grpc.CallOption) (*pb.ImportCSVResponse, error) {
	l.record(ctx)
	return &pb.ImportCSVResponse{}, nil
}
func (l *recordingLedger) ExportTransactionsCSV(ctx context.Context, _ *pb.ExportCSVRequest, _ ...grpc.CallOption) (*pb.ExportCSVResponse, error) {
	l.record(ctx)
	return &pb.ExportCSVResponse{Data: []byte("amount,category,description,date\n")}, nil
}
func (l *recordingLedger) Ready(context.Context, *emptypb.Empty, ...grpc.CallOption) (*emptypb.Empty, error) {
	return &emptypb.Empty{}, nil
}

// financialRoutes — все маршруты с данными пользователя.
var financialRoutes = []struct{ method, path, body string }{
	{"GET", "/api/transactions", ""},
	{"POST", "/api/transactions", `{"amount":1,"category":"a"}`},
	{"GET", "/api/budgets", ""},
	{"POST", "/api/budgets", `{"category":"a","limit":1}`},
	{"GET", "/api/reports/summary?from=2026-01-01&to=2026-01-31", ""},
	{"POST", "/api/transactions/bulk", `[{"amount":1,"category":"a"}]`},
	{"POST", "/api/transactions/import.csv", "amount,category,description,date\n1,a,,2026-01-01\n"},
	{"GET", "/api/transactions/export.csv", ""},
}

func TestFinancialRoutesRequireValidToken(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	expired := validClaims(stubOwner)
	expired.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	noExpiry := validClaims(stubOwner)
	noExpiry.ExpiresAt = nil
	wrongIssuer := validClaims(stubOwner)
	wrongIssuer.Issuer = "someone-else"
	badSubject := validClaims(stubOwner)
	badSubject.Subject = "alice"
	hs := jwt.SigningMethodHS256
	tokens := []struct{ name, header, message string }{
		{"missing", "", "missing bearer token"},
		{"wrong scheme", "Basic dXNlcjpwYXNz", "missing bearer token"},
		{"empty bearer", "Bearer ", "missing bearer token"},
		{"garbage", "Bearer not-a-jwt", "invalid token"},
		{"wrong signature", "Bearer " + signToken(t, hs, []byte("another-secret-another-secret-0123"), validClaims(stubOwner)), "invalid token"},
		{"expired", "Bearer " + signToken(t, hs, []byte(testSecret), expired), "token expired"},
		{"no expiry", "Bearer " + signToken(t, hs, []byte(testSecret), noExpiry), "invalid token"},
		{"wrong issuer", "Bearer " + signToken(t, hs, []byte(testSecret), wrongIssuer), "invalid token"},
		{"non-numeric subject", "Bearer " + signToken(t, hs, []byte(testSecret), badSubject), "invalid token"},
		{"HS512 not allowed", "Bearer " + signToken(t, jwt.SigningMethodHS512, []byte(testSecret), validClaims(stubOwner)), "invalid token"},
		{"RS256 not allowed", "Bearer " + signToken(t, jwt.SigningMethodRS256, rsaKey, validClaims(stubOwner)), "invalid token"},
		{"alg none", "Bearer " + signToken(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, validClaims(stubOwner)), "invalid token"},
	}
	for _, route := range financialRoutes {
		for _, token := range tokens {
			t.Run(route.method+" "+route.path+"/"+token.name, func(t *testing.T) {
				ledger := &recordingLedger{}
				handler := New(Config{Ledger: ledger, Auth: readyAuth{}, Tokens: testVerifier(t)})
				r := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
				if token.header != "" {
					r.Header.Set("Authorization", token.header)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				got := decodeResponse[map[string]string](t, w)
				if w.Code != http.StatusUnauthorized || got["error"] != token.message || ledger.calls != 0 {
					t.Fatalf("status=%d body=%s ledger calls=%d", w.Code, w.Body, ledger.calls)
				}
				if w.Header().Get("WWW-Authenticate") == "" {
					t.Fatal("missing WWW-Authenticate")
				}
			})
		}
	}
}

func TestValidTokenForwardsOwnerOnEveryRoute(t *testing.T) {
	ledger := &recordingLedger{}
	handler := New(Config{Ledger: ledger, Auth: readyAuth{}, Tokens: testVerifier(t)})
	token := "Bearer " + signToken(t, jwt.SigningMethodHS256, []byte(testSecret), validClaims(stubOwner))
	for _, route := range financialRoutes {
		r := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
		r.Header.Set("Authorization", token)
		// Клиентский заголовок не должен подменять владельца.
		r.Header.Set("X-User-Id", "1")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code >= 300 {
			t.Fatalf("%s %s: status=%d body=%s", route.method, route.path, w.Code, w.Body)
		}
	}
	if ledger.calls != len(financialRoutes) {
		t.Fatalf("ledger calls=%d", ledger.calls)
	}
	for _, owner := range ledger.owners {
		if owner != "42" {
			t.Fatalf("owners=%v", ledger.owners)
		}
	}
}

type authStub struct {
	authpb.AuthServiceClient
	register func(*authpb.Credentials) (*authpb.User, error)
	login    func(*authpb.Credentials) (*authpb.LoginResponse, error)
}

func (a authStub) Register(_ context.Context, r *authpb.Credentials, _ ...grpc.CallOption) (*authpb.User, error) {
	return a.register(r)
}
func (a authStub) Login(_ context.Context, r *authpb.Credentials, _ ...grpc.CallOption) (*authpb.LoginResponse, error) {
	return a.login(r)
}
func (authStub) Ready(context.Context, *emptypb.Empty, ...grpc.CallOption) (*emptypb.Empty, error) {
	return &emptypb.Empty{}, nil
}

func TestPublicRoutesWorkWithoutToken(t *testing.T) {
	auth := authStub{
		register: func(r *authpb.Credentials) (*authpb.User, error) {
			switch r.Email {
			case "taken@example.com":
				return nil, status.Error(codes.AlreadyExists, "user already exists")
			case "bad":
				return nil, status.Error(codes.InvalidArgument, "email must be a valid address")
			}
			return &authpb.User{Id: 7, Email: r.Email}, nil
		},
		login: func(r *authpb.Credentials) (*authpb.LoginResponse, error) {
			if r.Password != "correct-password" {
				return nil, status.Error(codes.Unauthenticated, "invalid email or password")
			}
			return &authpb.LoginResponse{AccessToken: "token", TokenType: "Bearer", ExpiresIn: 60, ExpiresAt: 1}, nil
		},
	}
	handler := New(Config{Ledger: &recordingLedger{}, Auth: auth, Tokens: testVerifier(t)})
	for _, tt := range []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"ping", "GET", "/ping", "", 200, `{"message":"pong"}`},
		{"ready", "GET", "/ready", "", 200, `{"status":"ready"}`},
		{"register", "POST", "/api/auth/register", `{"email":"new@example.com","password":"correct-password"}`, 201, `{"id":7,"email":"new@example.com"}`},
		{"register duplicate", "POST", "/api/auth/register", `{"email":"taken@example.com","password":"correct-password"}`, 409, `{"error":"user already exists"}`},
		{"register invalid", "POST", "/api/auth/register", `{"email":"bad","password":"x"}`, 400, `{"error":"email must be a valid address"}`},
		{"register unknown field", "POST", "/api/auth/register", `{"email":"a@b.c","password":"x","admin":true}`, 400, ""},
		{"login", "POST", "/api/auth/login", `{"email":"new@example.com","password":"correct-password"}`, 200, `{"access_token":"token","token_type":"Bearer","expires_in":60,"expires_at":1}`},
		{"login wrong password", "POST", "/api/auth/login", `{"email":"new@example.com","password":"wrong"}`, 401, `{"error":"invalid email or password"}`},
		{"login method", "GET", "/api/auth/login", "", 405, `{"error":"method not allowed"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := request(t, handler, tt.method, tt.path, tt.body, tt.status)
			if tt.want != "" && strings.TrimSpace(w.Body.String()) != tt.want {
				t.Fatalf("body=%s, want %s", w.Body, tt.want)
			}
		})
	}
}

func TestDocsArePublic(t *testing.T) {
	handler := New(Config{Ledger: &recordingLedger{}, Auth: readyAuth{}, Tokens: testVerifier(t)})
	for path, contentType := range map[string]string{"/openapi.yaml": "application/yaml; charset=utf-8", "/docs": "text/html; charset=utf-8"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != contentType || w.Body.Len() == 0 {
			t.Fatalf("%s: status=%d type=%q", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
}

func TestNewVerifierRejectsShortSecret(t *testing.T) {
	if _, err := NewVerifier([]byte("short")); err == nil {
		t.Fatal("short secret accepted")
	}
}

func TestReportPercentDTO(t *testing.T) {
	limit, percent := int64(10000), 30.0
	stub := reportStub{response: &pb.ReportSummaryResponse{From: "2026-01-01", To: "2026-01-31", Total: 4500, Categories: []*pb.CategoryTotal{
		{Category: "еда", Amount: 3000, Limit: &limit, LimitPercent: &percent},
		{Category: "такси", Amount: 1500},
	}}}
	w := request(t, testHandler(t, stub), "GET", "/api/reports/summary?from=2026-01-01&to=2026-01-31", "", 200)
	want := `{"from":"2026-01-01","to":"2026-01-31","total":4500,"categories":[` +
		`{"category":"еда","amount":3000,"limit":10000,"limit_percent":30},` +
		`{"category":"такси","amount":1500,"limit":null,"limit_percent":null}]}`
	if strings.TrimSpace(w.Body.String()) != want {
		t.Fatalf("body=%s", w.Body)
	}
}

type reportStub struct {
	pb.LedgerServiceClient
	response *pb.ReportSummaryResponse
}

func (s reportStub) GetReportSummary(context.Context, *pb.ReportSummaryRequest, ...grpc.CallOption) (*pb.ReportSummaryResponse, error) {
	return s.response, nil
}

func TestUnauthenticatedLedgerErrorIs401(t *testing.T) {
	code, message := ledgerErrorResponse(httptest.NewRequest("GET", "/", nil), status.Error(codes.Unauthenticated, "owner is required"))
	if code != http.StatusUnauthorized || message != "authentication required" {
		t.Fatalf("code=%d message=%q", code, message)
	}
}

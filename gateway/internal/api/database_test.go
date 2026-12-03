package api

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/borisboriov/hello-go/ledger/testutil"
)

func TestCreateReturnsInsertedID(t *testing.T) {
	handler := setupAPI(t)
	first := decodeResponse[TransactionResponse](t, request(t, handler, "POST", "/api/transactions",
		`{"amount":101,"category":"a","date":"2026-10-27"}`, 201))
	older := decodeResponse[TransactionResponse](t, request(t, handler, "POST", "/api/transactions",
		`{"amount":102,"category":"a","date":"2026-10-01"}`, 201))
	if older.ID <= first.ID || older.Amount != 102 || older.Date != "2026-10-01" {
		t.Fatalf("wrong inserted object: %+v", older)
	}
	rows := decodeResponse[[]TransactionResponse](t, request(t, handler, "GET", "/api/transactions", "", 200))
	if len(rows) != 2 || rows[0].ID != first.ID || rows[1].ID != older.ID {
		t.Fatalf("wrong order: %+v", rows)
	}
	request(t, handler, "POST", "/api/transactions", `{"amount":1,"category":"a","date":"2026-02-30"}`, 400)
}

func TestReportEndpoint(t *testing.T) {
	handler := setupAPI(t)
	testutil.ReportKey(t, ownerFor(t), "2042-06-01", "2042-06-30")
	request(t, handler, "POST", "/api/budgets", `{"category":"limited","limit":10000}`, 201)
	request(t, handler, "POST", "/api/transactions", `{"amount":125,"category":"a","date":"2042-06-10"}`, 201)
	request(t, handler, "POST", "/api/transactions", `{"amount":3000,"category":"limited","date":"2042-06-11"}`, 201)
	request(t, handler, "POST", "/api/transactions", `{"amount":8000,"category":"limited","date":"2042-06-12"}`, 409)
	path := "/api/reports/summary?from=2042-06-01&to=2042-06-30"
	// Первый запрос считает отчёт (холодный кеш), второй читает Redis: JSON совпадает.
	cold := request(t, handler, "GET", path, "", 200).Body.String()
	warm := request(t, handler, "GET", path, "", 200).Body.String()
	want := `{"from":"2042-06-01","to":"2042-06-30","total":3125,"categories":[` +
		`{"category":"a","amount":125,"limit":null,"limit_percent":null},` +
		`{"category":"limited","amount":3000,"limit":10000,"limit_percent":30}]}` + "\n"
	if cold != want || warm != want {
		t.Fatalf("report:\ncold=%s\nwarm=%s\nwant=%s", cold, warm, want)
	}
	// Новый лимит сбрасывает отчёты владельца: процент пересчитан сразу.
	request(t, handler, "POST", "/api/budgets", `{"category":"limited","limit":12000}`, 201)
	updated := decodeResponse[reportResponse](t, request(t, handler, "GET", path, "", 200))
	if got := updated.Categories[1]; *got.Limit != 12000 || *got.LimitPercent != 25 {
		t.Fatalf("after limit change: %+v", got)
	}
	request(t, handler, "GET", "/api/reports/summary", "", 400)
	request(t, handler, "GET", "/api/reports/summary?from=2042-07-01&to=2042-06-01", "", 400)
	request(t, handler, "POST", path, "{}", 405)
}

func TestBudgetsEndpointCache(t *testing.T) {
	handler := setupAPI(t)
	list := func() []BudgetResponse {
		return decodeResponse[[]BudgetResponse](t, request(t, handler, "GET", "/api/budgets", "", 200))
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("budgets: %+v", got)
	}
	request(t, handler, "POST", "/api/budgets", `{"category":"a","limit":100}`, 201)
	first, second := list(), list()
	if !reflect.DeepEqual(first, second) || len(first) != 1 || first[0].Limit != 100 {
		t.Fatalf("cached response differs: %+v vs %+v", first, second)
	}
	// Кеш прозрачен: обновление бюджета сразу видно в следующем списке.
	request(t, handler, "POST", "/api/budgets", `{"category":"a","limit":250}`, 201)
	if got := list(); len(got) != 1 || got[0].Limit != 250 {
		t.Fatalf("stale budgets after update: %+v", got)
	}
}

func TestDatabaseErrorsAre500(t *testing.T) {
	svc, closeFn := setupService(t)
	handler := testHandler(t, svc)
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/transactions", "/api/budgets", "/api/reports/summary?from=2026-01-01&to=2026-12-31"} {
		result := decodeResponse[map[string]string](t, request(t, handler, "GET", path, "", 500))
		if result["error"] != "internal server error" {
			t.Fatal(result)
		}
	}
	request(t, handler, "POST", "/api/budgets", `{"category":"a","limit":100}`, 500)
	request(t, handler, "POST", "/api/transactions", `{"category":"a","amount":1}`, 500)
}

func TestOwnersAreIsolated(t *testing.T) {
	svc, _ := setupService(t)
	alice, bob := testutil.Owner(t), testutil.Owner(t)
	as := func(owner int64) http.Handler {
		token := "Bearer " + signToken(t, jwt.SigningMethodHS256, []byte(testSecret), validClaims(owner))
		handler := New(Config{Ledger: svc, Auth: readyAuth{}, Tokens: testVerifier(t)})
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Authorization", token)
			handler.ServeHTTP(w, r)
		})
	}
	a, b := as(alice), as(bob)
	// Одна и та же категория у двух владельцев — независимые лимиты.
	request(t, a, "POST", "/api/budgets", `{"category":"еда","limit":100}`, 201)
	request(t, b, "POST", "/api/budgets", `{"category":"еда","limit":5000}`, 201)
	request(t, a, "POST", "/api/transactions", `{"amount":100,"category":"еда","date":"2043-01-02"}`, 201)
	request(t, b, "POST", "/api/transactions", `{"amount":4000,"category":"еда","date":"2043-01-02"}`, 201)
	request(t, a, "POST", "/api/transactions", `{"amount":1,"category":"еда","date":"2043-01-02"}`, 409)
	budgetsA := decodeResponse[[]BudgetResponse](t, request(t, a, "GET", "/api/budgets", "", 200))
	budgetsB := decodeResponse[[]BudgetResponse](t, request(t, b, "GET", "/api/budgets", "", 200))
	if len(budgetsA) != 1 || budgetsA[0].Limit != 100 || len(budgetsB) != 1 || budgetsB[0].Limit != 5000 {
		t.Fatalf("budgets leaked: a=%+v b=%+v", budgetsA, budgetsB)
	}
	txA := decodeResponse[[]TransactionResponse](t, request(t, a, "GET", "/api/transactions", "", 200))
	txB := decodeResponse[[]TransactionResponse](t, request(t, b, "GET", "/api/transactions", "", 200))
	if len(txA) != 1 || txA[0].Amount != 100 || len(txB) != 1 || txB[0].Amount != 4000 {
		t.Fatalf("transactions leaked: a=%+v b=%+v", txA, txB)
	}
	path := "/api/reports/summary?from=2043-01-01&to=2043-01-31"
	testutil.ReportKey(t, alice, "2043-01-01", "2043-01-31")
	testutil.ReportKey(t, bob, "2043-01-01", "2043-01-31")
	reportA := decodeResponse[reportResponse](t, request(t, a, "GET", path, "", 200))
	reportB := decodeResponse[reportResponse](t, request(t, b, "GET", path, "", 200))
	if reportA.Total != 100 || *reportA.Categories[0].LimitPercent != 100 || reportB.Total != 4000 || *reportB.Categories[0].LimitPercent != 80 {
		t.Fatalf("reports leaked: a=%+v b=%+v", reportA, reportB)
	}
	exportA := rawRequest(t, a, "GET", "/api/transactions/export.csv", 200).Body.String()
	if exportA != "amount,category,description,date\n100,еда,,2043-01-02\n" {
		t.Fatalf("export leaked: %q", exportA)
	}
}

func TestCSVImportExportWithLedger(t *testing.T) {
	handler := setupAPI(t)
	request(t, handler, "POST", "/api/budgets", `{"category":"csv-food","limit":10000}`, 201)
	body := "\uFEFFamount,category,description,date\r\n" +
		"3000,csv-food,\"обед, кафе \"\"Ромашка\"\"\",2044-03-01\r\n" +
		"abc,csv-food,bad amount,2044-03-01\r\n" +
		"20000,csv-food,over budget,2044-03-02\r\n" +
		"150,csv-taxi,\"многострочное\nописание\",2044-03-03\r\n" +
		"1,csv-taxi,no date field\r\n" +
		"5,csv-taxi,bad date,2044-02-30\r\n"
	w := request(t, handler, "POST", "/api/transactions/import.csv?workers=2", body, 200)
	got := decodeResponse[csvImportResponse](t, w)
	want := csvImportResponse{Accepted: 2, Rejected: 4, Errors: []csvImportErrorResponse{
		{Row: 2, Line: 3, Error: "amount must be an integer number of kopecks"},
		{Row: 3, Line: 4, Error: "budget exceeded"},
		{Row: 5, Line: 7, Error: "record must have 4 fields, got 3"},
		{Row: 6, Line: 8, Error: "transaction date must be YYYY-MM-DD"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summary=%+v\nwant=%+v", got, want)
	}
	export := rawRequest(t, handler, "GET", "/api/transactions/export.csv?from=2044-03-01&to=2044-03-31", 200)
	if ct := export.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Fatalf("Content-Type=%q", ct)
	}
	wantCSV := "amount,category,description,date\n" +
		"3000,csv-food,\"обед, кафе \"\"Ромашка\"\"\",2044-03-01\n" +
		"150,csv-taxi,\"многострочное\nописание\",2044-03-03\n"
	if export.Body.String() != wantCSV {
		t.Fatalf("export=%q\nwant=%q", export.Body.String(), wantCSV)
	}
	// Неверный заголовок: 400 и ни одной новой записи.
	before := decodeResponse[[]TransactionResponse](t, request(t, handler, "GET", "/api/transactions", "", 200))
	request(t, handler, "POST", "/api/transactions/import.csv", "sum,category,description,date\n1,x,,2044-03-01\n", 400)
	request(t, handler, "POST", "/api/transactions/import.csv", "amount,category,description,date\n1,\"x,,2044-03-01\n", 400)
	after := decodeResponse[[]TransactionResponse](t, request(t, handler, "GET", "/api/transactions", "", 200))
	if len(after) != len(before) {
		t.Fatalf("rejected file wrote rows: before=%d after=%d", len(before), len(after))
	}
}

package service

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

func TestParseCSV(t *testing.T) {
	for _, tt := range []struct {
		name      string
		data      string
		headerErr bool
		syntaxErr bool
		records   []csvRecord
		failures  []domain.CSVImportError
	}{
		{name: "empty file", data: "", headerErr: true},
		{name: "wrong header", data: "amount;category;description;date\n", headerErr: true},
		{name: "missing column", data: "amount,category,date\n1,a,2026-01-01\n", headerErr: true},
		{name: "header only", data: "amount,category,description,date\n"},
		{name: "header case and spaces", data: " Amount , CATEGORY,description,date\n5,a,,2026-01-01\n",
			records: []csvRecord{{row: 1, line: 2, tx: domain.Transaction{Amount: 5, Category: "a", Date: "2026-01-01"}}}},
		{name: "bom and crlf", data: "\xEF\xBB\xBFamount,category,description,date\r\n7,b,x,2026-01-02\r\n",
			records: []csvRecord{{row: 1, line: 2, tx: domain.Transaction{Amount: 7, Category: "b", Description: "x", Date: "2026-01-02"}}}},
		{name: "quotes commas and newline",
			data: "amount,category,description,date\n" + `10,еда,"обед, кафе ""Ромашка""",2026-01-03` + "\n" + `20,еда,"две` + "\n" + `строки",2026-01-04` + "\n" + "30,еда,,2026-01-05\n",
			records: []csvRecord{
				{row: 1, line: 2, tx: domain.Transaction{Amount: 10, Category: "еда", Description: `обед, кафе "Ромашка"`, Date: "2026-01-03"}},
				{row: 2, line: 3, tx: domain.Transaction{Amount: 20, Category: "еда", Description: "две\nстроки", Date: "2026-01-04"}},
				{row: 3, line: 5, tx: domain.Transaction{Amount: 30, Category: "еда", Date: "2026-01-05"}},
			}},
		{name: "row errors", data: "amount,category,description,date\n1.5,a,,2026-01-01\n2,a\n,a,,2026-01-01\n3,a,,2026-01-01,extra\n4,a,,2026-01-01\n",
			records: []csvRecord{{row: 5, line: 6, tx: domain.Transaction{Amount: 4, Category: "a", Date: "2026-01-01"}}},
			failures: []domain.CSVImportError{
				{Row: 1, Line: 2, Err: &domain.ValidationError{Err: errors.New("amount must be an integer number of kopecks")}},
				{Row: 2, Line: 3, Err: &domain.ValidationError{Err: errors.New("record must have 4 fields, got 2")}},
				{Row: 3, Line: 4, Err: &domain.ValidationError{Err: errors.New("amount must be an integer number of kopecks")}},
				{Row: 4, Line: 5, Err: &domain.ValidationError{Err: errors.New("record must have 4 fields, got 5")}},
			}},
		{name: "broken quotes", data: "amount,category,description,date\n1,\"a,,2026-01-01\n", syntaxErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			records, failures, err := parseCSV([]byte(tt.data))
			switch {
			case tt.headerErr:
				if !errors.Is(err, domain.ErrCSVHeader) {
					t.Fatalf("err=%v", err)
				}
				return
			case tt.syntaxErr:
				if err == nil || errors.Is(err, domain.ErrCSVHeader) {
					t.Fatalf("err=%v", err)
				}
				return
			case err != nil:
				t.Fatal(err)
			}
			if len(records) == 0 && len(tt.records) == 0 {
				records = tt.records
			}
			if !reflect.DeepEqual(records, tt.records) {
				t.Fatalf("records=%+v\nwant=%+v", records, tt.records)
			}
			if len(failures) != len(tt.failures) {
				t.Fatalf("failures=%+v", failures)
			}
			for i := range failures {
				if failures[i].Row != tt.failures[i].Row || failures[i].Line != tt.failures[i].Line || failures[i].Err.Error() != tt.failures[i].Err.Error() {
					t.Fatalf("failure %d=%+v, want %+v", i, failures[i], tt.failures[i])
				}
			}
		})
	}
}

func TestImportCSVMapsPoolErrorsToRecords(t *testing.T) {
	store := &testStore{budget: domain.Budget{Category: "food", Limit: 100}, findErr: nil}
	var mu sync.Mutex
	runner := importRunner(func(_ context.Context, fn func(domain.Repositories) error) error {
		mu.Lock()
		defer mu.Unlock()
		// Лимит 100 копеек на всё: сумма учитывает уже сохранённые записи.
		store.spent = 0
		for _, tx := range store.saved {
			store.spent += int64(tx.Amount)
		}
		return fn(domain.Repositories{Budgets: store, Expenses: store})
	})
	svc := New(domain.Repositories{}, runner, nil, nil, nil)
	data := "amount,category,description,date\n" +
		"bad,food,,2026-01-01\n" + // запись 1: ошибка разбора
		"40,food,,2026-01-01\n" + // запись 2: принята
		"0,food,,2026-01-01\n" + // запись 3: ошибка валидации в Ledger
		"500,food,,2026-01-01\n" // запись 4: превышает лимит сама по себе
	summary, err := svc.ImportCSV(context.Background(), testOwner, []byte(data), 2)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Accepted != 1 || summary.Rejected != 3 || len(summary.Errors) != 3 {
		t.Fatalf("summary=%+v", summary)
	}
	wantRows := []int{1, 3, 4}
	wantLines := []int{2, 4, 5}
	for i, failure := range summary.Errors {
		if failure.Row != wantRows[i] || failure.Line != wantLines[i] {
			t.Fatalf("failure %d=%+v", i, failure)
		}
	}
	if !errors.Is(summary.Errors[2].Err, domain.ErrBudgetExceeded) {
		t.Fatalf("over budget error=%v", summary.Errors[2].Err)
	}
}

func TestImportCSVHeaderErrorWritesNothing(t *testing.T) {
	runner := importRunner(func(context.Context, func(domain.Repositories) error) error {
		t.Fatal("storage must not be called")
		return nil
	})
	svc := New(domain.Repositories{}, runner, nil, nil, nil)
	_, err := svc.ImportCSV(context.Background(), testOwner, []byte("sum,category\n1,a\n"), 1)
	var validation *domain.ValidationError
	if !errors.As(err, &validation) || !errors.Is(err, domain.ErrCSVHeader) {
		t.Fatalf("err=%v", err)
	}
}

type exportStub struct {
	from, to string
	rows     []domain.Transaction
}

func (e *exportStub) ExportTransactions(_ context.Context, _ int64, from, to string) ([]domain.Transaction, error) {
	e.from, e.to = from, to
	return e.rows, nil
}

func TestExportCSV(t *testing.T) {
	export := &exportStub{rows: []domain.Transaction{
		{Amount: 3000, Category: "еда", Description: `обед, кафе "Ромашка"`, Date: "2026-01-01"},
		{Amount: 150, Category: "такси", Description: "две\nстроки", Date: "2026-01-02"},
	}}
	svc := New(domain.Repositories{}, nil, nil, nil, nil).WithExport(export)
	got, err := svc.ExportCSV(context.Background(), testOwner, "2026-01-01", "2026-01-31")
	want := "amount,category,description,date\n3000,еда,\"обед, кафе \"\"Ромашка\"\"\",2026-01-01\n150,такси,\"две\nстроки\",2026-01-02\n"
	if err != nil || string(got) != want || export.from != "2026-01-01" || export.to != "2026-01-31" {
		t.Fatalf("got=%q err=%v period=%s..%s", got, err, export.from, export.to)
	}
	// Экспорт и импорт используют один формат: файл читается обратно без потерь.
	records, failures, err := parseCSV(got)
	if err != nil || len(failures) != 0 || len(records) != 2 || records[0].tx.Description != export.rows[0].Description || records[1].tx.Description != export.rows[1].Description {
		t.Fatalf("round trip: %+v %+v %v", records, failures, err)
	}
	for _, period := range [][2]string{{"2026-01-01", ""}, {"", "2026-01-31"}, {"2026-02-01", "2026-01-01"}, {"bad", "2026-01-01"}} {
		if _, err := svc.ExportCSV(context.Background(), testOwner, period[0], period[1]); !errors.Is(err, domain.ErrInvalidReportDates) {
			t.Fatalf("period=%v err=%v", period, err)
		}
	}
	if all, err := svc.ExportCSV(context.Background(), testOwner, "", ""); err != nil || len(all) == 0 || export.from != "" {
		t.Fatalf("export all: %v", err)
	}
}

func TestReportPercent(t *testing.T) {
	reports := &testReports{
		result: domain.ReportSummary{From: "2026-01-01", To: "2026-01-31", Categories: []domain.CategoryTotal{
			{Category: "еда", Amount: 3000}, {Category: "кафе", Amount: 175}, {Category: "такси", Amount: 900},
		}},
		limits: map[string]int64{"еда": 10000, "кафе": 600, "книги": 500},
	}
	svc := New(domain.Repositories{}, nil, reports, nil, nil)
	got, err := svc.GetReportSummary(context.Background(), testOwner, "2026-01-01", "2026-01-31")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		category string
		amount   int64
		limit    any
		percent  any
	}
	var rows []row
	for _, c := range got.Categories {
		r := row{category: c.Category, amount: c.Amount}
		if c.Limit != nil {
			r.limit, r.percent = *c.Limit, *c.LimitPercent
		} else if c.LimitPercent != nil {
			t.Fatal("percent without limit")
		}
		rows = append(rows, r)
	}
	want := []row{{"еда", 3000, int64(10000), 30.0}, {"кафе", 175, int64(600), 29.17}, {"такси", 900, nil, nil}}
	if got.Total != 4075 || !reflect.DeepEqual(rows, want) {
		t.Fatalf("total=%d rows=%+v", got.Total, rows)
	}
}

func TestOwnerIsRequired(t *testing.T) {
	svc := New(domain.Repositories{}, nil, nil, nil, nil)
	ctx := context.Background()
	checks := map[string]error{
		"SetBudget": svc.SetBudget(ctx, 0, domain.Budget{Category: "a", Limit: 1}),
		"AddTx":     svc.AddTransaction(ctx, 0, domain.Transaction{Category: "a", Amount: 1}),
	}
	_, checks["ListBudgets"] = svc.ListBudgets(ctx, 0)
	_, checks["ListTx"] = svc.ListTransactions(ctx, 0)
	_, checks["Report"] = svc.GetReportSummary(ctx, 0, "2026-01-01", "2026-01-31")
	_, checks["Import"] = svc.ImportTransactions(ctx, 0, nil, 1)
	_, checks["ImportCSV"] = svc.ImportCSV(ctx, 0, nil, 1)
	_, checks["ExportCSV"] = svc.ExportCSV(ctx, 0, "", "")
	for name, err := range checks {
		if !errors.Is(err, domain.ErrOwnerRequired) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

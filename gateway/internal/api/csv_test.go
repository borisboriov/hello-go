package api

import (
	"context"
	"net/http/httptest"
	"reflect"
	"testing"

	pb "github.com/borisboriov/hello-go/gateway/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type csvStub struct {
	pb.LedgerServiceClient
	importCSV func(*pb.ImportCSVRequest) (*pb.ImportCSVResponse, error)
	exportCSV func(*pb.ExportCSVRequest) (*pb.ExportCSVResponse, error)
}

func (s csvStub) ImportTransactionsCSV(_ context.Context, r *pb.ImportCSVRequest, _ ...grpc.CallOption) (*pb.ImportCSVResponse, error) {
	return s.importCSV(r)
}
func (s csvStub) ExportTransactionsCSV(_ context.Context, r *pb.ExportCSVRequest, _ ...grpc.CallOption) (*pb.ExportCSVResponse, error) {
	return s.exportCSV(r)
}

func TestCSVImportPassesFileAndMapsSummary(t *testing.T) {
	body := "amount,category,description,date\n1,a,\"x, y\",2026-01-01\n"
	stub := csvStub{importCSV: func(r *pb.ImportCSVRequest) (*pb.ImportCSVResponse, error) {
		if string(r.Data) != body || r.Workers != 3 {
			t.Fatalf("data=%q workers=%d", r.Data, r.Workers)
		}
		return &pb.ImportCSVResponse{Accepted: 1, Rejected: 1, Errors: []*pb.CSVImportError{{Row: 2, Line: 3, Error: "budget exceeded"}}}, nil
	}}
	w := request(t, testHandler(t, stub), "POST", "/api/transactions/import.csv?workers=3", body, 200)
	got := decodeResponse[csvImportResponse](t, w)
	want := csvImportResponse{Accepted: 1, Rejected: 1, Errors: []csvImportErrorResponse{{Row: 2, Line: 3, Error: "budget exceeded"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestCSVImportErrors(t *testing.T) {
	stub := csvStub{importCSV: func(*pb.ImportCSVRequest) (*pb.ImportCSVResponse, error) {
		return nil, status.Error(codes.InvalidArgument, "CSV header must be exactly: amount,category,description,date")
	}}
	w := request(t, testHandler(t, stub), "POST", "/api/transactions/import.csv", "bad\n", 400)
	if got := decodeResponse[map[string]string](t, w)["error"]; got != "CSV header must be exactly: amount,category,description,date" {
		t.Fatal(got)
	}
	request(t, testHandler(t, stub), "POST", "/api/transactions/import.csv?workers=0", "", 400)
	request(t, testHandler(t, stub), "GET", "/api/transactions/import.csv", "", 405)
	request(t, testHandler(t, stub), "POST", "/api/transactions/export.csv", "", 405)
}

func TestCSVExport(t *testing.T) {
	data := "amount,category,description,date\n3000,еда,\"обед, кафе\",2026-01-01\n"
	stub := csvStub{exportCSV: func(r *pb.ExportCSVRequest) (*pb.ExportCSVResponse, error) {
		if r.From == "bad" {
			return nil, status.Error(codes.InvalidArgument, "from and to must be YYYY-MM-DD with from <= to")
		}
		if r.From != "2026-01-01" || r.To != "2026-01-31" {
			t.Fatalf("period=%s..%s", r.From, r.To)
		}
		return &pb.ExportCSVResponse{Data: []byte(data)}, nil
	}}
	handler := testHandler(t, stub)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/transactions/export.csv?from=2026-01-01&to=2026-01-31", nil))
	if w.Code != 200 || w.Body.String() != data || w.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
		w.Header().Get("Content-Disposition") != `attachment; filename="transactions.csv"` {
		t.Fatalf("status=%d headers=%v body=%q", w.Code, w.Header(), w.Body)
	}
	request(t, handler, "GET", "/api/transactions/export.csv?from=bad", "", 400)
}

package api

import pb "github.com/borisboriov/hello-go/gateway/ledger/v1"

type CreateTransactionRequest struct {
	Amount      int    `json:"amount"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Date        string `json:"date"`
}

type TransactionResponse struct {
	ID          int    `json:"id"`
	Amount      int    `json:"amount"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Date        string `json:"date"`
}

type CreateBudgetRequest struct {
	Category string `json:"category"`
	Limit    int    `json:"limit"`
}

type BudgetResponse struct {
	Category string `json:"category"`
	Limit    int    `json:"limit"`
}

func (r CreateTransactionRequest) message() *pb.Transaction {
	return &pb.Transaction{Amount: int64(r.Amount), Category: r.Category, Description: r.Description, Date: r.Date}
}

func transactionResponse(t *pb.Transaction) TransactionResponse {
	return TransactionResponse{ID: int(t.Id), Amount: int(t.Amount), Category: t.Category, Description: t.Description, Date: t.Date}
}

type reportResponse struct {
	From       string          `json:"from"`
	To         string          `json:"to"`
	Total      int64           `json:"total"`
	Categories []categoryTotal `json:"categories"`
}

// categoryTotal повторяет JSON кешированного отчёта Ledger. limit и
// limit_percent равны null, если у категории нет лимита.
type categoryTotal struct {
	Category     string   `json:"category"`
	Amount       int64    `json:"amount"`
	Limit        *int64   `json:"limit"`
	LimitPercent *float64 `json:"limit_percent"`
}

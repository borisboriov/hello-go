package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/borisboriov/hello-go/ledger/internal/domain"
)

type csvRecord struct {
	row, line int
	tx        domain.Transaction
}

// ImportCSV разбирает файл целиком и только потом сохраняет записи через
// ImportTransactions. Неверный заголовок или синтаксис CSV возвращают
// ValidationError без записи в БД; ошибки отдельных записей попадают в сводку.
func (s *Service) ImportCSV(ctx context.Context, userID int64, data []byte, workers int) (domain.CSVImportSummary, error) {
	if err := checkOwner(userID); err != nil {
		return domain.CSVImportSummary{}, err
	}
	records, failures, err := parseCSV(data)
	if err != nil {
		return domain.CSVImportSummary{}, &domain.ValidationError{Err: err}
	}
	transactions := make([]domain.Transaction, len(records))
	for i, record := range records {
		transactions[i] = record.tx
	}
	summary, err := s.ImportTransactions(ctx, userID, transactions, workers)
	// Индексы пула относятся к отфильтрованному срезу, их переводим в номера записей.
	for _, failure := range summary.Errors {
		record := records[failure.Index]
		failures = append(failures, domain.CSVImportError{Row: record.row, Line: record.line, Err: failure.Err})
	}
	slices.SortFunc(failures, func(a, b domain.CSVImportError) int { return a.Row - b.Row })
	result := domain.CSVImportSummary{
		Accepted: summary.Accepted,
		Rejected: int64(len(failures)),
		Errors:   failures,
	}
	return result, err
}

func parseCSV(data []byte) ([]csvRecord, []domain.CSVImportError, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")) // UTF-8 BOM
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1 // число полей проверяется для каждой записи отдельно
	header, err := reader.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil, domain.ErrCSVHeader
	}
	if err != nil {
		return nil, nil, fmt.Errorf("invalid CSV: %w", err)
	}
	for i := range header {
		header[i] = strings.ToLower(strings.TrimSpace(header[i]))
	}
	if !slices.Equal(header, domain.CSVHeader) {
		return nil, nil, domain.ErrCSVHeader
	}
	records := make([]csvRecord, 0)
	failures := make([]domain.CSVImportError, 0)
	for row := 1; ; row++ {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("invalid CSV: %w", err)
		}
		line, _ := reader.FieldPos(0)
		tx, err := csvTransaction(fields)
		if err != nil {
			failures = append(failures, domain.CSVImportError{Row: row, Line: line, Err: &domain.ValidationError{Err: err}})
			continue
		}
		records = append(records, csvRecord{row: row, line: line, tx: tx})
	}
	return records, failures, nil
}

func csvTransaction(fields []string) (domain.Transaction, error) {
	if len(fields) != len(domain.CSVHeader) {
		return domain.Transaction{}, fmt.Errorf("record must have %d fields, got %d", len(domain.CSVHeader), len(fields))
	}
	amount, err := strconv.ParseInt(strings.TrimSpace(fields[0]), 10, 64)
	if err != nil {
		return domain.Transaction{}, errors.New("amount must be an integer number of kopecks")
	}
	if amount > 99999999999999 || amount < -99999999999999 {
		return domain.Transaction{}, errors.New("transaction amount exceeds NUMERIC(14,2)")
	}
	return domain.Transaction{
		Amount:      int(amount),
		Category:    fields[1],
		Description: fields[2],
		Date:        strings.TrimSpace(fields[3]),
	}, nil
}

// ExportCSV выгружает расходы владельца за период в формате domain.CSVHeader.
// Пустые from и to означают выгрузку без ограничения по датам.
func (s *Service) ExportCSV(ctx context.Context, userID int64, from, to string) ([]byte, error) {
	if err := checkOwner(userID); err != nil {
		return nil, err
	}
	if (from != "" || to != "") && !validPeriod(from, to) {
		return nil, domain.ErrInvalidReportDates
	}
	if s.export == nil {
		return nil, errors.New("CSV export is not configured")
	}
	transactions, err := s.export.ExportTransactions(ctx, userID, from, to)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	writer := csv.NewWriter(&out)
	if err := writer.Write(domain.CSVHeader); err != nil {
		return nil, err
	}
	for _, tx := range transactions {
		if err := writer.Write([]string{strconv.Itoa(tx.Amount), tx.Category, tx.Description, tx.Date}); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return out.Bytes(), ctx.Err()
}

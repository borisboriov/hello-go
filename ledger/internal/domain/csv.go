package domain

import "errors"

// CSVHeader фиксирует формат файла: UTF-8, разделитель — запятая, суммы в
// копейках, даты YYYY-MM-DD.
var CSVHeader = []string{"amount", "category", "description", "date"}

// ErrCSVHeader возвращается до любой записи, если заголовок не совпадает с CSVHeader.
var ErrCSVHeader = errors.New("CSV header must be exactly: amount,category,description,date")

// CSVImportError связывает отказ с исходной записью: Row — номер записи данных
// с единицы (без заголовка), Line — строка файла, где запись начинается.
type CSVImportError struct {
	Row  int
	Line int
	Err  error
}

type CSVImportSummary struct {
	Accepted int64
	Rejected int64
	Errors   []CSVImportError
}

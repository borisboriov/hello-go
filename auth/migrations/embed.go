// Package migrations содержит схему Auth. Версии хранятся в отдельной таблице
// auth_goose_db_version, чтобы не пересекаться с миграциями Ledger в той же БД.
package migrations

import "embed"

// TableName — таблица версий Goose для миграций Auth.
const TableName = "auth_goose_db_version"

//go:embed *.sql
var Files embed.FS

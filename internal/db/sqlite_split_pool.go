/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/config"
)

const (
	defaultSQLiteReadMaxOpenConns = 16
	defaultSQLiteReadMinOpenConns = 4
	defaultSQLiteReadMaxIdleConns = 4
)

type sqliteSplitConnPool struct {
	writeDB *sql.DB
	readDB  *sql.DB
}

var (
	_ gorm.ConnPool       = (*sqliteSplitConnPool)(nil)
	_ gorm.TxBeginner     = (*sqliteSplitConnPool)(nil)
	_ gorm.GetDBConnector = (*sqliteSplitConnPool)(nil)
)

func openSQLiteSplitConnPool(sqlitePath string, dbConfig config.DatabaseConfig) (*sqliteSplitConnPool, string, error) {
	writeDSN := buildSQLiteDSN(sqlitePath)
	writeDB, err := sql.Open(sqlite.DriverName, writeDSN)
	if err != nil {
		return nil, "", fmt.Errorf("failed to open sqlite write pool: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	writeDB.SetConnMaxLifetime(0)
	writeDB.SetConnMaxIdleTime(0)

	ctx, cancel := context.WithTimeout(context.Background(), defaultDialTimeout)
	defer cancel()
	if err := writeDB.PingContext(ctx); err != nil {
		_ = writeDB.Close()
		return nil, "", fmt.Errorf("failed to initialize sqlite write pool: %w", err)
	}

	if sqliteUsesSharedMemory(sqlitePath) {
		return &sqliteSplitConnPool{writeDB: writeDB}, writeDSN, nil
	}

	readDSN := buildSQLiteReadDSN(sqlitePath)
	readDB, err := sql.Open(sqlite.DriverName, readDSN)
	if err != nil {
		_ = writeDB.Close()
		return nil, "", fmt.Errorf("failed to open sqlite read pool: %w", err)
	}
	configureSQLiteReadPool(readDB, dbConfig)

	if err := readDB.PingContext(ctx); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, "", fmt.Errorf("failed to initialize sqlite read pool: %w", err)
	}

	return &sqliteSplitConnPool{
		writeDB: writeDB,
		readDB:  readDB,
	}, writeDSN, nil
}

func configureSQLiteReadPool(readDB *sql.DB, dbConfig config.DatabaseConfig) {
	maxOpen := dbConfig.MaxOpenConn
	if maxOpen <= 0 {
		maxOpen = runtime.NumCPU() * 2
		if maxOpen < defaultSQLiteReadMinOpenConns {
			maxOpen = defaultSQLiteReadMinOpenConns
		}
	}
	if maxOpen > defaultSQLiteReadMaxOpenConns {
		maxOpen = defaultSQLiteReadMaxOpenConns
	}
	maxIdle := dbConfig.MaxIdleConn
	if maxIdle <= 0 {
		maxIdle = defaultSQLiteReadMaxIdleConns
	}
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}

	readDB.SetMaxOpenConns(maxOpen)
	readDB.SetMaxIdleConns(maxIdle)
	if dbConfig.ConnMaxLifetime > 0 {
		readDB.SetConnMaxLifetime(time.Duration(dbConfig.ConnMaxLifetime) * time.Second)
	} else {
		readDB.SetConnMaxLifetime(0)
	}
	if dbConfig.ConnMaxIdleTime > 0 {
		readDB.SetConnMaxIdleTime(time.Duration(dbConfig.ConnMaxIdleTime) * time.Second)
	} else {
		readDB.SetConnMaxIdleTime(defaultConnMaxIdleTime)
	}
}

func buildSQLiteReadDSN(sqlitePath string) string {
	return appendSQLiteDSNParams(
		sqlitePath,
		"_pragma=query_only(ON)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32000)",
	)
}

func appendSQLiteDSNParams(sqlitePath, params string) string {
	if sqlitePath == "" {
		sqlitePath = "./data/stx.db"
	}
	base := sqlitePath
	if !strings.HasPrefix(base, "file:") {
		base = "file:" + base
	}
	if strings.Contains(base, "?") {
		return base + "&" + params
	}
	return base + "?" + params
}

func sqliteUsesSharedMemory(path string) bool {
	trimmed := strings.TrimSpace(path)
	return trimmed == ":memory:" || strings.Contains(trimmed, "mode=memory") || strings.HasPrefix(trimmed, "file::memory:")
}

func (p *sqliteSplitConnPool) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	if p.readDB != nil && isSQLiteReadOnlyQuery(query) {
		return p.readDB.PrepareContext(ctx, query)
	}
	return p.writeDB.PrepareContext(ctx, query)
}

func (p *sqliteSplitConnPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	return p.writeDB.ExecContext(ctx, query, args...)
}

func (p *sqliteSplitConnPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	if p.readDB != nil && isSQLiteReadOnlyQuery(query) {
		return p.readDB.QueryContext(ctx, query, args...)
	}
	return p.writeDB.QueryContext(ctx, query, args...)
}

func (p *sqliteSplitConnPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	if p.readDB != nil && isSQLiteReadOnlyQuery(query) {
		return p.readDB.QueryRowContext(ctx, query, args...)
	}
	return p.writeDB.QueryRowContext(ctx, query, args...)
}

func (p *sqliteSplitConnPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	return p.writeDB.BeginTx(ctx, opts)
}

func (p *sqliteSplitConnPool) GetDBConn() (*sql.DB, error) {
	if p == nil || p.writeDB == nil {
		return nil, gorm.ErrInvalidDB
	}
	return p.writeDB, nil
}

func (p *sqliteSplitConnPool) ReadDB() *sql.DB {
	if p == nil {
		return nil
	}
	return p.readDB
}

func (p *sqliteSplitConnPool) Close() error {
	if p == nil {
		return nil
	}
	var errs []error
	if p.readDB != nil {
		if err := p.readDB.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if p.writeDB != nil {
		if err := p.writeDB.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func isSQLiteReadOnlyQuery(query string) bool {
	trimmed := stripLeadingSQLComments(query)
	if trimmed == "" {
		return false
	}
	word := leadingSQLKeyword(trimmed)
	switch word {
	case "SELECT":
		return true
	case "WITH":
		return !containsWriteKeywordOutsideQuotes(trimmed)
	default:
		return false
	}
}

func stripLeadingSQLComments(s string) string {
	for {
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		switch {
		case strings.HasPrefix(s, "--"):
			idx := strings.IndexByte(s, '\n')
			if idx < 0 {
				return ""
			}
			s = s[idx+1:]
		case strings.HasPrefix(s, "/*"):
			idx := strings.Index(s[2:], "*/")
			if idx < 0 {
				return ""
			}
			s = s[idx+4:]
		default:
			return s
		}
	}
}

func leadingSQLKeyword(s string) string {
	end := 0
	for end < len(s) && ((s[end] >= 'a' && s[end] <= 'z') || (s[end] >= 'A' && s[end] <= 'Z')) {
		end++
	}
	if end == 0 {
		return ""
	}
	if end < len(s) {
		next := s[end]
		if next != ' ' && next != '\t' && next != '\n' && next != '\r' && next != '(' && next != '*' {
			return ""
		}
	}
	return strings.ToUpper(s[:end])
}

func containsWriteKeywordOutsideQuotes(s string) bool {
	inSingle := false
	inDouble := false
	inBacktick := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inSingle:
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
				} else {
					inSingle = false
				}
			}
		case inDouble:
			if c == '"' {
				inDouble = false
			}
		case inBacktick:
			if c == '`' {
				inBacktick = false
			}
		case c == '\'':
			inSingle = true
		case c == '"':
			inDouble = true
		case c == '`':
			inBacktick = true
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_':
			start := i
			for i+1 < len(s) && ((s[i+1] >= 'a' && s[i+1] <= 'z') || (s[i+1] >= 'A' && s[i+1] <= 'Z') || (s[i+1] >= '0' && s[i+1] <= '9') || s[i+1] == '_') {
				i++
			}
			switch strings.ToUpper(s[start : i+1]) {
			case "INSERT", "UPDATE", "DELETE", "REPLACE", "CREATE", "ALTER", "DROP":
				return true
			}
		}
	}
	return false
}

type NamedSQLDB struct {
	Name string
	DB   *sql.DB
}

func DBStatsTargets(database *gorm.DB) []NamedSQLDB {
	if database == nil {
		return nil
	}
	if database.Dialector != nil {
		if pool, ok := database.ConnPool.(*sqliteSplitConnPool); ok && pool != nil {
			out := make([]NamedSQLDB, 0, 2)
			if pool.writeDB != nil {
				out = append(out, NamedSQLDB{Name: "stx_write", DB: pool.writeDB})
			}
			if pool.readDB != nil {
				out = append(out, NamedSQLDB{Name: "stx_read", DB: pool.readDB})
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	if sqlDB, err := database.DB(); err == nil && sqlDB != nil {
		return []NamedSQLDB{{Name: "stx", DB: sqlDB}}
	}
	return nil
}

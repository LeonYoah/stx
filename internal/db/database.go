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
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	"gorm.io/plugin/opentelemetry/tracing"

	"github.com/LeonYoah/stx/internal/config"
	appLogger "github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

var globalDB *gorm.DB

const (
	DatabaseTypeSQLite   = "sqlite"
	DatabaseTypeMySQL    = "mysql"
	DatabaseTypePostgres = "postgres"

	defaultMaxIdleConns    = 10
	defaultMaxOpenConns    = 50
	defaultConnMaxLifetime = 30 * time.Minute
	defaultConnMaxIdleTime = 5 * time.Minute
	defaultDialTimeout     = 10 * time.Second
	defaultIOTimeout       = 30 * time.Second
)

func InitDatabase() error {
	ctx := context.Background()
	if globalDB != nil {
		appLogger.Debug(ctx, "database already initialized, skipping")
		return nil
	}

	dbConfig := config.Config.Database
	if !dbConfig.Enabled {
		appLogger.Info(ctx, "database disabled by configuration")
		return nil
	}

	database, err := OpenDB(dbConfig)
	if err != nil {
		return err
	}

	globalDB = database
	return nil
}

func OpenDB(dbConfig config.DatabaseConfig) (*gorm.DB, error) {
	ctx := context.Background()
	var err error
	var dialector gorm.Dialector
	var sqlitePool *sqliteSplitConnPool

	dbType := strings.ToLower(strings.TrimSpace(dbConfig.Type))
	if dbType == "" {
		dbType = DatabaseTypeSQLite
	}

	switch dbType {
	case DatabaseTypeSQLite:
		dialector, sqlitePool, err = initSQLiteDialector(dbConfig)
	case DatabaseTypeMySQL:
		dialector, err = initMySQLDialector(dbConfig)
	case DatabaseTypePostgres:
		dialector, err = initPostgresDialector(dbConfig)
	default:
		return nil, fmt.Errorf("[Database] unsupported database type %q, expected sqlite, mysql, or postgres", dbType)
	}

	if err != nil {
		return nil, fmt.Errorf("[Database] failed to initialize %s driver: %w", dbType, err)
	}

	cleanupOnErr := func() {
		if sqlitePool != nil {
			_ = sqlitePool.Close()
		}
	}

	slowThreshold := time.Duration(dbConfig.SlowThresholdMs) * time.Millisecond
	database, err := gorm.Open(dialector, &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
		SkipDefaultTransaction:                   true,
		TranslateError:                           true,
		Logger:                                   getGormLogger(dbConfig.LogLevel, slowThreshold),
		NowFunc:                                  timex.Now,
	})
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("[Database] failed to connect to %s database: %w", dbType, err)
	}

	if err := database.Use(UTCPlugin{}); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("[Database] failed to register UTC plugin: %w", err)
	}

	if err := database.Use(tracing.NewPlugin(tracing.WithoutMetrics())); err != nil {
		appLogger.Warn(ctx, "failed to initialize database tracing plugin", zap.Error(err))
	}

	if dbType != DatabaseTypeSQLite {
		if err := configureConnectionPool(database, dbConfig); err != nil {
			return nil, fmt.Errorf("[Database] failed to configure connection pool: %w", err)
		}
	}

	appLogger.Info(ctx, "database connected", zap.String("type", dbType))
	return database, nil
}

func buildSQLiteDSN(sqlitePath string) string {
	return appendSQLiteDSNParams(
		sqlitePath,
		"_txlock=immediate&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32000)&_pragma=wal_autocheckpoint(1000)",
	)
}

func initSQLiteDialector(dbConfig config.DatabaseConfig) (gorm.Dialector, *sqliteSplitConnPool, error) {
	sqlitePath := dbConfig.SQLitePath
	if sqlitePath == "" {
		sqlitePath = "./data/stx.db"
	}

	if !sqliteUsesSharedMemory(sqlitePath) && !strings.HasPrefix(sqlitePath, "file:") {
		dir := filepath.Dir(sqlitePath)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, nil, fmt.Errorf("failed to create sqlite directory: %w", err)
		}
	}

	appLogger.Debug(context.Background(), "opening sqlite database", zap.String("path", sqlitePath))
	pool, writeDSN, err := openSQLiteSplitConnPool(sqlitePath, dbConfig)
	if err != nil {
		return nil, nil, err
	}
	return &sqlite.Dialector{
		DriverName: sqlite.DriverName,
		DSN:        writeDSN,
		Conn:       pool,
	}, pool, nil
}

func buildMySQLDSN(dbConfig config.DatabaseConfig) string {
	cfg := mysqldriver.NewConfig()
	cfg.User = dbConfig.Username
	cfg.Passwd = dbConfig.Password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(dbConfig.Host, strconv.Itoa(dbConfig.Port))
	cfg.DBName = dbConfig.Database
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.Timeout = defaultDialTimeout
	cfg.ReadTimeout = defaultIOTimeout
	cfg.WriteTimeout = defaultIOTimeout
	cfg.Params = map[string]string{
		"charset":   "utf8mb4",
		"time_zone": "'+00:00'",
	}
	return cfg.FormatDSN()
}

func initMySQLDialector(dbConfig config.DatabaseConfig) (gorm.Dialector, error) {
	appLogger.Debug(context.Background(), "opening mysql database",
		zap.String("host", dbConfig.Host),
		zap.Int("port", dbConfig.Port),
		zap.String("database", dbConfig.Database),
	)
	return mysql.Open(buildMySQLDSN(dbConfig)), nil
}

func buildPostgresDSN(dbConfig config.DatabaseConfig) string {
	sslMode := strings.TrimSpace(dbConfig.SSLMode)
	if sslMode == "" {
		sslMode = "disable"
	}
	query := url.Values{}
	query.Set("sslmode", sslMode)
	query.Set("TimeZone", "UTC")
	query.Set("connect_timeout", strconv.Itoa(int(defaultDialTimeout.Seconds())))
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(dbConfig.Username, dbConfig.Password),
		Host:     net.JoinHostPort(dbConfig.Host, strconv.Itoa(dbConfig.Port)),
		Path:     dbConfig.Database,
		RawQuery: query.Encode(),
	}
	return u.String()
}

func initPostgresDialector(dbConfig config.DatabaseConfig) (gorm.Dialector, error) {
	appLogger.Debug(context.Background(), "opening postgres database",
		zap.String("host", dbConfig.Host),
		zap.Int("port", dbConfig.Port),
		zap.String("database", dbConfig.Database),
	)
	return postgres.Open(buildPostgresDSN(dbConfig)), nil
}

func configureConnectionPool(database *gorm.DB, dbConfig config.DatabaseConfig) error {
	if database == nil {
		return fmt.Errorf("database instance is nil")
	}
	sqlDB, err := database.DB()
	if err != nil {
		return fmt.Errorf("failed to obtain underlying sql.DB: %w", err)
	}

	maxOpen := dbConfig.MaxOpenConn
	if maxOpen <= 0 {
		maxOpen = defaultMaxOpenConns
	}
	maxIdle := dbConfig.MaxIdleConn
	if maxIdle <= 0 {
		maxIdle = defaultMaxIdleConns
	}
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	connMaxLifetime := defaultConnMaxLifetime
	if dbConfig.ConnMaxLifetime > 0 {
		connMaxLifetime = time.Duration(dbConfig.ConnMaxLifetime) * time.Second
	}
	connMaxIdleTime := defaultConnMaxIdleTime
	if dbConfig.ConnMaxIdleTime > 0 {
		connMaxIdleTime = time.Duration(dbConfig.ConnMaxIdleTime) * time.Second
	}

	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetConnMaxLifetime(connMaxLifetime)
	sqlDB.SetConnMaxIdleTime(connMaxIdleTime)

	return nil
}

func getGormLogger(level string, slowThreshold time.Duration) gormlogger.Interface {
	var logLevel gormlogger.LogLevel
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "silent":
		logLevel = gormlogger.Silent
	case "error":
		logLevel = gormlogger.Error
	case "warn", "warning":
		logLevel = gormlogger.Warn
	case "info", "debug":
		logLevel = gormlogger.Info
	default:
		logLevel = gormlogger.Warn
	}
	return newZapGormLogger(logLevel, slowThreshold)
}

func GetDB(ctx context.Context) *gorm.DB {
	if globalDB == nil {
		return nil
	}
	return globalDB.WithContext(ctx)
}

func GetGlobalDB() *gorm.DB {
	return globalDB
}

func SetGlobalDB(database *gorm.DB) {
	globalDB = database
}

func CloseDB(database *gorm.DB) error {
	if database == nil {
		return nil
	}
	if database.Config != nil {
		if closer, ok := database.Config.ConnPool.(interface{ Close() error }); ok {
			return closer.Close()
		}
	}
	sqlDB, err := database.DB()
	if err != nil {
		return fmt.Errorf("failed to obtain underlying sql.DB: %w", err)
	}
	return sqlDB.Close()
}

func CloseDatabase() error {
	if globalDB == nil {
		return nil
	}
	target := globalDB
	globalDB = nil
	return CloseDB(target)
}

func IsDatabaseInitialized() bool {
	return globalDB != nil
}

func GetDatabaseType() string {
	return config.Config.Database.Type
}

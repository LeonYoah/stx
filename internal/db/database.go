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
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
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

	dbType := dbConfig.Type
	if dbType == "" {
		dbType = DatabaseTypeSQLite
	}

	switch dbType {
	case DatabaseTypeSQLite:
		dialector, err = initSQLiteDialector(dbConfig.SQLitePath)
	case DatabaseTypeMySQL:
		dialector, err = initMySQLDialector(dbConfig)
	case DatabaseTypePostgres:
		dialector, err = initPostgresDialector(dbConfig)
	default:
		return nil, fmt.Errorf("[Database] 不支持的数据库类型: %s，支持的类型: sqlite, mysql, postgres", dbType)
	}

	if err != nil {
		return nil, fmt.Errorf("[Database] 初始化 %s 驱动失败: %w", dbType, err)
	}

	database, err := gorm.Open(dialector, &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
		Logger:                                   getGormLogger(dbConfig.LogLevel),
		NowFunc:                                  timex.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("[Database] 连接 %s 数据库失败: %w", dbType, err)
	}

	if err := database.Use(UTCPlugin{}); err != nil {
		return nil, fmt.Errorf("[Database] 注册 UTC 插件失败: %w", err)
	}

	if err := database.Use(tracing.NewPlugin(tracing.WithoutMetrics())); err != nil {
		appLogger.Warn(ctx, "failed to initialize database tracing plugin", zap.Error(err))
	}

	if dbType == DatabaseTypeSQLite {
		if err := configureSQLiteRuntime(database, dbConfig); err != nil {
			return nil, fmt.Errorf("[Database] 配置 SQLite 运行时失败: %w", err)
		}
	} else {
		if err := configureConnectionPool(database, dbConfig); err != nil {
			return nil, fmt.Errorf("[Database] 配置连接池失败: %w", err)
		}
	}

	appLogger.Info(ctx, "database connected", zap.String("type", dbType))
	return database, nil
}

func initSQLiteDialector(sqlitePath string) (gorm.Dialector, error) {
	if sqlitePath == "" {
		sqlitePath = "./data/stx.db"
	}

	dir := filepath.Dir(sqlitePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("创建 SQLite 目录失败: %w", err)
	}

	appLogger.Debug(context.Background(), "opening sqlite database", zap.String("path", sqlitePath))
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_txlock=immediate",
		sqlitePath,
	)
	return sqlite.Open(dsn), nil
}

func initMySQLDialector(dbConfig config.DatabaseConfig) (gorm.Dialector, error) {
	dsn := fmt.Sprintf(
		"%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=UTC&time_zone=%%27%%2B00%%3A00%%27",
		dbConfig.Username,
		dbConfig.Password,
		dbConfig.Host,
		dbConfig.Port,
		dbConfig.Database,
	)
	appLogger.Debug(context.Background(), "opening mysql database",
		zap.String("host", dbConfig.Host),
		zap.Int("port", dbConfig.Port),
		zap.String("database", dbConfig.Database),
	)
	return mysql.Open(dsn), nil
}

func initPostgresDialector(dbConfig config.DatabaseConfig) (gorm.Dialector, error) {
	dsn := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=disable TimeZone=UTC",
		dbConfig.Host,
		dbConfig.Port,
		dbConfig.Username,
		dbConfig.Password,
		dbConfig.Database,
	)
	appLogger.Debug(context.Background(), "opening postgres database",
		zap.String("host", dbConfig.Host),
		zap.Int("port", dbConfig.Port),
		zap.String("database", dbConfig.Database),
	)
	return postgres.Open(dsn), nil
}

func configureConnectionPool(database *gorm.DB, dbConfig config.DatabaseConfig) error {
	if database == nil {
		return fmt.Errorf("database instance is nil")
	}
	sqlDB, err := database.DB()
	if err != nil {
		return fmt.Errorf("获取底层数据库连接失败: %w", err)
	}

	if dbConfig.MaxIdleConn > 0 {
		sqlDB.SetMaxIdleConns(dbConfig.MaxIdleConn)
	}
	if dbConfig.MaxOpenConn > 0 {
		sqlDB.SetMaxOpenConns(dbConfig.MaxOpenConn)
	}
	if dbConfig.ConnMaxLifetime > 0 {
		sqlDB.SetConnMaxLifetime(time.Duration(dbConfig.ConnMaxLifetime) * time.Second)
	}

	return nil
}

func configureSQLiteRuntime(database *gorm.DB, dbConfig config.DatabaseConfig) error {
	if database == nil {
		return fmt.Errorf("database instance is nil")
	}
	sqlDB, err := database.DB()
	if err != nil {
		return fmt.Errorf("获取底层 SQLite 连接失败: %w", err)
	}
	if sqliteUsesSharedMemory(dbConfig.SQLitePath) {
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
		sqlDB.SetConnMaxLifetime(0)
		return nil
	}
	maxOpen := dbConfig.MaxOpenConn
	if maxOpen <= 0 || maxOpen > 16 {
		maxOpen = 16
	}
	maxIdle := dbConfig.MaxIdleConn
	if maxIdle <= 0 || maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	if dbConfig.ConnMaxLifetime > 0 {
		sqlDB.SetConnMaxLifetime(time.Duration(dbConfig.ConnMaxLifetime) * time.Second)
	} else {
		sqlDB.SetConnMaxLifetime(0)
	}
	return nil
}

func sqliteUsesSharedMemory(path string) bool {
	trimmed := strings.TrimSpace(path)
	return trimmed == ":memory:" || strings.Contains(trimmed, "mode=memory") || strings.HasPrefix(trimmed, "file::memory:")
}

func getGormLogger(level string) gormlogger.Interface {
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
	return newZapGormLogger(logLevel)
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

func CloseDatabase() error {
	if globalDB == nil {
		return nil
	}

	sqlDB, err := globalDB.DB()
	globalDB = nil
	if err != nil {
		return fmt.Errorf("获取底层数据库连接失败: %w", err)
	}

	return sqlDB.Close()
}

func IsDatabaseInitialized() bool {
	return globalDB != nil
}

func GetDatabaseType() string {
	return config.Config.Database.Type
}

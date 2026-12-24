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

package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
	DriverMySQL    = "mysql"
)

var nonIdentCharRe = regexp.MustCompile(`[^a-z0-9_]+`)

type options struct {
	driver                 string
	prefix                 string
	logger                 logger.Interface
	skipDefaultTransaction bool
	translateError         bool
	nowFunc                func() time.Time
	useSchemaIsolation     bool
}

type Option func(*options)

func WithDriver(driver string) Option {
	return func(o *options) {
		o.driver = normalizeDriver(driver)
	}
}

func WithPrefix(prefix string) Option {
	return func(o *options) {
		o.prefix = prefix
	}
}

func WithLogger(l logger.Interface) Option {
	return func(o *options) {
		o.logger = l
	}
}

func WithNowFunc(fn func() time.Time) Option {
	return func(o *options) {
		o.nowFunc = fn
	}
}

func WithSkipDefaultTransaction(skip bool) Option {
	return func(o *options) {
		o.skipDefaultTransaction = skip
	}
}

func WithTranslateError(translate bool) Option {
	return func(o *options) {
		o.translateError = translate
	}
}

func WithSchemaIsolation(enabled bool) Option {
	return func(o *options) {
		o.useSchemaIsolation = enabled
	}
}

func defaultOptions(t *testing.T, opts ...Option) options {
	o := options{
		driver:                 SelectedDriver(),
		prefix:                 t.Name(),
		logger:                 logger.Default.LogMode(logger.Silent),
		skipDefaultTransaction: true,
		translateError:         true,
		useSchemaIsolation:     true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

func normalizeDriver(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", DriverSQLite:
		return DriverSQLite
	case DriverPostgres, "postgresql", "pg":
		return DriverPostgres
	case DriverMySQL:
		return DriverMySQL
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func SelectedDriver() string {
	return normalizeDriver(os.Getenv("STX_TEST_DB_DRIVER"))
}

func RequireMultiDB() bool {
	return isTruthy(firstNonEmptyEnv("STX_TEST_REQUIRE_MULTI_DB", "REQUIRE_MULTI_DB"))
}

func PropertyTestRuns(sqliteRuns, externalDBRuns int) int {
	if SelectedDriver() == DriverSQLite {
		return sqliteRuns
	}
	return externalDBRuns
}

func HasExplicitConfig(driver string) bool {
	switch normalizeDriver(driver) {
	case DriverPostgres:
		return hasAnyEnv(
			"STX_TEST_POSTGRES_HOST", "STX_TEST_POSTGRES_PORT", "STX_TEST_POSTGRES_USER",
			"STX_TEST_POSTGRES_PASSWORD", "STX_TEST_POSTGRES_DB",
			"TEST_POSTGRES_HOST", "TEST_POSTGRES_PORT", "TEST_POSTGRES_USER",
			"TEST_POSTGRES_PASSWORD", "TEST_POSTGRES_DB",
			"STX_TEST_PG_HOST", "STX_TEST_PG_PORT", "STX_TEST_PG_USER",
			"STX_TEST_PG_PASSWORD", "STX_TEST_PG_DATABASE", "STX_TEST_PG_DB",
		)
	case DriverMySQL:
		return hasAnyEnv(
			"STX_TEST_MYSQL_HOST", "STX_TEST_MYSQL_PORT", "STX_TEST_MYSQL_USER",
			"STX_TEST_MYSQL_PASSWORD", "STX_TEST_MYSQL_DB", "STX_TEST_MYSQL_DATABASE",
			"TEST_MYSQL_HOST", "TEST_MYSQL_PORT", "TEST_MYSQL_USER",
			"TEST_MYSQL_PASSWORD", "TEST_MYSQL_DB",
		)
	default:
		return true
	}
}

func PostgresConfig() config.DatabaseConfig {
	host := firstNonEmptyEnv("STX_TEST_POSTGRES_HOST", "TEST_POSTGRES_HOST", "STX_TEST_PG_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := parsePort(firstNonEmptyEnv("STX_TEST_POSTGRES_PORT", "TEST_POSTGRES_PORT", "STX_TEST_PG_PORT"), 5432)
	user := firstNonEmptyEnv("STX_TEST_POSTGRES_USER", "TEST_POSTGRES_USER", "STX_TEST_PG_USER")
	if user == "" {
		user = "stx"
	}
	password := firstNonEmptyEnvWithPresent("STX_TEST_POSTGRES_PASSWORD", "TEST_POSTGRES_PASSWORD", "STX_TEST_PG_PASSWORD")
	if password == "" {
		password = "stx_password_2026"
	}
	dbName := firstNonEmptyEnv("STX_TEST_POSTGRES_DB", "TEST_POSTGRES_DB", "STX_TEST_PG_DATABASE", "STX_TEST_PG_DB")
	if dbName == "" {
		dbName = "stx"
	}
	sslMode := firstNonEmptyEnv("STX_TEST_POSTGRES_SSLMODE", "TEST_POSTGRES_SSLMODE")
	if sslMode == "" {
		sslMode = "disable"
	}
	return config.DatabaseConfig{
		Enabled:  true,
		Type:     DriverPostgres,
		Host:     host,
		Port:     port,
		Username: user,
		Password: password,
		Database: dbName,
		SSLMode:  sslMode,
		LogLevel: "silent",
	}
}

func MySQLConfig() config.DatabaseConfig {
	host := firstNonEmptyEnv("STX_TEST_MYSQL_HOST", "TEST_MYSQL_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := parsePort(firstNonEmptyEnv("STX_TEST_MYSQL_PORT", "TEST_MYSQL_PORT"), 3306)
	user := firstNonEmptyEnv("STX_TEST_MYSQL_USER", "TEST_MYSQL_USER")
	if user == "" {
		user = "root"
	}
	password, passwordSet := lookupFirstEnv("STX_TEST_MYSQL_PASSWORD", "TEST_MYSQL_PASSWORD")
	if !passwordSet {
		password = "root"
	}
	dbName := firstNonEmptyEnv("STX_TEST_MYSQL_DB", "STX_TEST_MYSQL_DATABASE", "TEST_MYSQL_DB")
	if dbName == "" {
		dbName = "stx_test"
	}
	return config.DatabaseConfig{
		Enabled:  true,
		Type:     DriverMySQL,
		Host:     host,
		Port:     port,
		Username: user,
		Password: password,
		Database: dbName,
		LogLevel: "silent",
	}
}

func Open(t *testing.T, opts ...Option) (*gorm.DB, func()) {
	t.Helper()
	o := defaultOptions(t, opts...)
	switch o.driver {
	case DriverSQLite:
		return openSQLite(t, o)
	case DriverPostgres:
		return openPostgres(t, o)
	case DriverMySQL:
		return openMySQL(t, o)
	default:
		t.Fatalf("unsupported STX_TEST_DB_DRIVER %q", o.driver)
		return nil, nil
	}
}

func OpenIsolatedConfig(t *testing.T, driver string, opts ...Option) (config.DatabaseConfig, func()) {
	t.Helper()
	o := defaultOptions(t, append(opts, WithDriver(driver), WithSchemaIsolation(false))...)
	switch o.driver {
	case DriverSQLite:
		path := filepath.Join(t.TempDir(), uniqueIdent(o.prefix)+".db")
		return config.DatabaseConfig{
			Enabled:    true,
			Type:       DriverSQLite,
			SQLitePath: path,
			LogLevel:   "silent",
		}, func() {}
	case DriverPostgres:
		cfg := PostgresConfig()
		admin, err := openPostgresAdmin(cfg, cfg.Database)
		if err != nil {
			t.Fatalf("open postgres admin failed (%s:%d/%s): %v", cfg.Host, cfg.Port, cfg.Database, err)
		}
		dbName := uniqueIdent(o.prefix)
		if err := admin.Exec(fmt.Sprintf(`CREATE DATABASE "%s"`, dbName)).Error; err != nil {
			closeGormDB(admin)
			t.Fatalf("create postgres test database %q failed: %v", dbName, err)
		}
		var once sync.Once
		cleanup := func() {
			once.Do(func() {
				_ = admin.Exec(fmt.Sprintf(`DROP DATABASE IF EXISTS "%s" WITH (FORCE)`, dbName)).Error
				closeGormDB(admin)
			})
		}
		t.Cleanup(cleanup)
		cfg.Database = dbName
		return cfg, cleanup
	case DriverMySQL:
		cfg := MySQLConfig()
		admin, err := openMySQLAdmin(cfg)
		if err != nil {
			t.Fatalf("open mysql admin failed (%s:%d): %v", cfg.Host, cfg.Port, err)
		}
		dbName := uniqueIdent(o.prefix)
		if err := admin.Exec(fmt.Sprintf("CREATE DATABASE `%s` DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", dbName)).Error; err != nil {
			closeGormDB(admin)
			t.Fatalf("create mysql test database %q failed: %v", dbName, err)
		}
		var once sync.Once
		cleanup := func() {
			once.Do(func() {
				_ = admin.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", dbName)).Error
				closeGormDB(admin)
			})
		}
		t.Cleanup(cleanup)
		cfg.Database = dbName
		return cfg, cleanup
	default:
		t.Fatalf("unsupported driver %q", o.driver)
		return config.DatabaseConfig{}, nil
	}
}

func OpenConfiguredCrossDBs(t *testing.T, opts ...Option) map[string]*gorm.DB {
	t.Helper()
	dbs := map[string]*gorm.DB{}
	sqliteDB, _ := Open(t, append(opts, WithDriver(DriverSQLite))...)
	dbs[DriverSQLite] = sqliteDB

	requireAll := RequireMultiDB()
	for _, driver := range []string{DriverPostgres, DriverMySQL} {
		explicit := HasExplicitConfig(driver)
		if !requireAll && !explicit {
			if !probeDriver(driver) {
				t.Logf("[%s] no reachable instance detected, skipping", driver)
				continue
			}
		}
		database, _ := Open(t, append(opts, WithDriver(driver))...)
		dbs[driver] = database
	}
	return dbs
}

func ProbeReachable(driver string) bool {
	return probeDriver(driver)
}

func openSQLite(t *testing.T, o options) (*gorm.DB, func()) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), uniqueIdent(o.prefix)+".db")
	dsn := dbPath + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)"
	database, err := gorm.Open(sqlite.Open(dsn), buildGormConfig(o))
	if err != nil {
		t.Fatalf("open sqlite test database failed: %v", err)
	}
	if sqlDB, err := database.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			closeGormDB(database)
		})
	}
	t.Cleanup(cleanup)
	return database, cleanup
}

func openPostgres(t *testing.T, o options) (*gorm.DB, func()) {
	t.Helper()
	cfg := PostgresConfig()
	if !o.useSchemaIsolation {
		isolatedCfg, dropDB := OpenIsolatedConfig(t, DriverPostgres, WithPrefix(o.prefix))
		database, err := gorm.Open(postgres.Open(buildPostgresDSN(isolatedCfg, "")), buildGormConfig(o))
		if err != nil {
			dropDB()
			t.Fatalf("open postgres test database %q failed: %v", isolatedCfg.Database, err)
		}
		pingDB(t, database, DriverPostgres)
		var once sync.Once
		cleanup := func() {
			once.Do(func() {
				closeGormDB(database)
				dropDB()
			})
		}
		t.Cleanup(cleanup)
		return database, cleanup
	}

	admin, err := openPostgresAdmin(cfg, cfg.Database)
	if err != nil {
		t.Fatalf("open postgres admin failed (%s:%d/%s): %v", cfg.Host, cfg.Port, cfg.Database, err)
	}
	schema := uniqueIdent(o.prefix)
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, schema)).Error; err != nil {
		closeGormDB(admin)
		t.Fatalf("create postgres test schema %q failed: %v", schema, err)
	}
	database, err := gorm.Open(postgres.Open(buildPostgresDSN(cfg, schema)), buildGormConfig(o))
	if err != nil {
		_ = admin.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schema)).Error
		closeGormDB(admin)
		t.Fatalf("open postgres test schema %q failed: %v", schema, err)
	}
	pingDB(t, database, DriverPostgres)
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			closeGormDB(database)
			_ = admin.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schema)).Error
			closeGormDB(admin)
		})
	}
	t.Cleanup(cleanup)
	return database, cleanup
}

func openMySQL(t *testing.T, o options) (*gorm.DB, func()) {
	t.Helper()
	isolatedCfg, dropDB := OpenIsolatedConfig(t, DriverMySQL, WithPrefix(o.prefix))
	database, err := gorm.Open(mysql.Open(buildMySQLDSN(isolatedCfg, isolatedCfg.Database)), buildGormConfig(o))
	if err != nil {
		dropDB()
		t.Fatalf("open mysql test database %q failed: %v", isolatedCfg.Database, err)
	}
	pingDB(t, database, DriverMySQL)
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			closeGormDB(database)
			dropDB()
		})
	}
	t.Cleanup(cleanup)
	return database, cleanup
}

func openPostgresAdmin(cfg config.DatabaseConfig, dbName string) (*gorm.DB, error) {
	adminCfg := cfg
	adminCfg.Database = dbName
	admin, err := gorm.Open(postgres.Open(buildPostgresDSN(adminCfg, "")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, err
	}
	sqlDB, err := admin.DB()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return admin, nil
}

func openMySQLAdmin(cfg config.DatabaseConfig) (*gorm.DB, error) {
	admin, err := gorm.Open(mysql.Open(buildMySQLDSN(cfg, "")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, err
	}
	sqlDB, err := admin.DB()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return admin, nil
}

func buildPostgresDSN(cfg config.DatabaseConfig, searchPath string) string {
	sslMode := strings.TrimSpace(cfg.SSLMode)
	if sslMode == "" {
		sslMode = "disable"
	}
	query := url.Values{}
	query.Set("sslmode", sslMode)
	query.Set("TimeZone", "UTC")
	query.Set("connect_timeout", "10")
	if searchPath != "" {
		query.Set("search_path", searchPath)
	}
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(cfg.Username, cfg.Password),
		Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Path:     cfg.Database,
		RawQuery: query.Encode(),
	}
	return u.String()
}

func buildMySQLDSN(cfg config.DatabaseConfig, dbName string) string {
	mc := mysqldriver.NewConfig()
	mc.User = cfg.Username
	mc.Passwd = cfg.Password
	mc.Net = "tcp"
	mc.Addr = net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	mc.DBName = dbName
	mc.ParseTime = true
	mc.Loc = time.UTC
	mc.Timeout = 10 * time.Second
	mc.ReadTimeout = 30 * time.Second
	mc.WriteTimeout = 30 * time.Second
	mc.Params = map[string]string{
		"charset":   "utf8mb4",
		"time_zone": "'+00:00'",
	}
	return mc.FormatDSN()
}

func buildGormConfig(o options) *gorm.Config {
	cfg := &gorm.Config{
		Logger:                 o.logger,
		SkipDefaultTransaction: o.skipDefaultTransaction,
		TranslateError:         o.translateError,
	}
	if o.nowFunc != nil {
		cfg.NowFunc = o.nowFunc
	}
	return cfg
}

func pingDB(t *testing.T, database *gorm.DB, driver string) {
	t.Helper()
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("get %s sql.DB failed: %v", driver, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		t.Fatalf("ping %s test database failed: %v", driver, err)
	}
}

func probeDriver(driver string) bool {
	switch normalizeDriver(driver) {
	case DriverPostgres:
		cfg := PostgresConfig()
		admin, err := openPostgresAdmin(cfg, cfg.Database)
		if err != nil {
			return false
		}
		closeGormDB(admin)
		return true
	case DriverMySQL:
		cfg := MySQLConfig()
		admin, err := openMySQLAdmin(cfg)
		if err != nil {
			return false
		}
		closeGormDB(admin)
		return true
	default:
		return false
	}
}

func closeGormDB(database *gorm.DB) {
	if database == nil {
		return
	}
	if sqlDB, err := database.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

func uniqueIdent(prefix string) string {
	clean := nonIdentCharRe.ReplaceAllString(strings.ToLower(prefix), "_")
	clean = strings.Trim(clean, "_")
	if len(clean) > 28 {
		clean = clean[:28]
	}
	if clean == "" {
		clean = "db"
	}
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return "stx_t_" + clean + "_" + hex.EncodeToString(buf[:])
}

func firstNonEmptyEnv(keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmptyEnvWithPresent(keys ...string) string {
	v, _ := lookupFirstEnv(keys...)
	return v
}

func lookupFirstEnv(keys ...string) (string, bool) {
	for _, key := range keys {
		if v, ok := os.LookupEnv(key); ok {
			return v, true
		}
	}
	return "", false
}

func hasAnyEnv(keys ...string) bool {
	for _, key := range keys {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

func parsePort(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p <= 0 || p > 65535 {
		return fallback
	}
	return p
}

func isTruthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "y", "on":
		return true
	default:
		return false
	}
}

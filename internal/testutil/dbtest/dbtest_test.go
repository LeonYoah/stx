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
	"regexp"
	"strings"
	"testing"
)

func TestSelectedDriverAndRequireMultiDB(t *testing.T) {
	t.Setenv("STX_TEST_DB_DRIVER", "postgresql")
	if got := SelectedDriver(); got != DriverPostgres {
		t.Fatalf("expected %q, got %q", DriverPostgres, got)
	}
	t.Setenv("STX_TEST_DB_DRIVER", "pg")
	if got := SelectedDriver(); got != DriverPostgres {
		t.Fatalf("expected %q, got %q", DriverPostgres, got)
	}
	t.Setenv("STX_TEST_DB_DRIVER", "")
	if got := SelectedDriver(); got != DriverSQLite {
		t.Fatalf("expected %q, got %q", DriverSQLite, got)
	}

	t.Setenv("STX_TEST_REQUIRE_MULTI_DB", "1")
	t.Setenv("REQUIRE_MULTI_DB", "")
	if !RequireMultiDB() {
		t.Fatal("expected RequireMultiDB true when STX_TEST_REQUIRE_MULTI_DB=1")
	}
	t.Setenv("STX_TEST_REQUIRE_MULTI_DB", "")
	t.Setenv("REQUIRE_MULTI_DB", "true")
	if !RequireMultiDB() {
		t.Fatal("expected RequireMultiDB true when REQUIRE_MULTI_DB=true")
	}
	t.Setenv("REQUIRE_MULTI_DB", "")
	if RequireMultiDB() {
		t.Fatal("expected RequireMultiDB false when unset")
	}
}

func TestConfigPrecedenceAndAliases(t *testing.T) {
	t.Setenv("STX_TEST_PG_PORT", "15432")
	t.Setenv("TEST_POSTGRES_PORT", "25432")
	t.Setenv("STX_TEST_POSTGRES_PORT", "35432")
	t.Setenv("STX_TEST_PG_DATABASE", "legacy_pg")
	t.Setenv("TEST_POSTGRES_DB", "")
	t.Setenv("STX_TEST_POSTGRES_DB", "")
	pgCfg := PostgresConfig()
	if pgCfg.Port != 35432 || pgCfg.Database != "legacy_pg" {
		t.Fatalf("unexpected postgres config: %+v", pgCfg)
	}

	t.Setenv("STX_TEST_MYSQL_PORT", "")
	t.Setenv("TEST_MYSQL_PORT", "3307")
	t.Setenv("STX_TEST_MYSQL_DATABASE", "legacy_mysql")
	t.Setenv("STX_TEST_MYSQL_DB", "")
	t.Setenv("TEST_MYSQL_DB", "")
	t.Setenv("STX_TEST_MYSQL_PASSWORD", "")
	t.Setenv("TEST_MYSQL_PASSWORD", "mysql_fallback_pw")
	if got := MySQLConfig().Password; got != "mysql_fallback_pw" {
		t.Fatalf("expected mysql fallback password %q, got %q", "mysql_fallback_pw", got)
	}
	t.Setenv("TEST_MYSQL_PASSWORD", "")
	mysqlCfg := MySQLConfig()
	if mysqlCfg.Port != 3307 || mysqlCfg.Database != "legacy_mysql" || mysqlCfg.Password != "" {
		t.Fatalf("unexpected mysql config: %+v", mysqlCfg)
	}

	t.Setenv("STX_TEST_POSTGRES_PASSWORD", "")
	t.Setenv("TEST_POSTGRES_PASSWORD", "fallback_pw")
	t.Setenv("STX_TEST_PG_PASSWORD", "legacy_pw")
	if got := PostgresConfig().Password; got != "fallback_pw" {
		t.Fatalf("expected non-empty fallback password %q, got %q", "fallback_pw", got)
	}

	t.Setenv("STX_TEST_POSTGRES_PASSWORD", "")
	t.Setenv("TEST_POSTGRES_PASSWORD", "")
	t.Setenv("STX_TEST_PG_PASSWORD", "")
	if got := PostgresConfig().Password; got != "" {
		t.Fatalf("expected explicit empty password for trust auth, got %q", got)
	}
}

func TestPostgresDefaultPasswordWhenUnset(t *testing.T) {
	if got := resolvePasswordEnv("stx_password_2026", "STX_UNSET_A", "STX_UNSET_B"); got != "stx_password_2026" {
		t.Fatalf("expected default password when unset, got %q", got)
	}
}

func TestUniqueIdentIsSafeAndBounded(t *testing.T) {
	ident := uniqueIdent("TestCluster/SubCase-With Very Long Name!!! 1234567890")
	if len(ident) > 63 {
		t.Fatalf("identifier too long (%d): %s", len(ident), ident)
	}
	if !regexp.MustCompile(`^[a-z0-9_]+$`).MatchString(ident) {
		t.Fatalf("identifier contains unsafe chars: %s", ident)
	}
	if !strings.HasPrefix(ident, "stx_t_") {
		t.Fatalf("expected prefix stx_t_, got %s", ident)
	}
}

func TestOpenSQLiteCreatesIsolatedDB(t *testing.T) {
	database, cleanup := Open(t, WithDriver(DriverSQLite))
	defer cleanup()
	var result int
	if err := database.Raw("SELECT 1").Scan(&result).Error; err != nil || result != 1 {
		t.Fatalf("sqlite smoke query failed: result=%d err=%v", result, err)
	}
}

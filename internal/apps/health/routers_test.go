/*
 * MIT License
 *
 * Copyright (c) 2025 linux.do
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

package health

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
)

func openReadyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := db.OpenDB(config.DatabaseConfig{
		Enabled:    true,
		Type:       db.DatabaseTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "ready.db"),
		LogLevel:   "silent",
	})
	if err != nil {
		t.Fatalf("OpenDB failed: %v", err)
	}
	return database
}

func performReady(t *testing.T) (int, ReadyResponse) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/v1/health/ready", Ready)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/health/ready", nil))
	var body struct {
		Data ReadyResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal ready response: %v", err)
	}
	return w.Code, body.Data
}

func TestReady_OKWhenDatabaseUp(t *testing.T) {
	database := openReadyTestDB(t)
	original := readyDBProvider
	readyDBProvider = func() *gorm.DB { return database }
	t.Cleanup(func() { readyDBProvider = original })

	code, resp := performReady(t)
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d (resp=%+v)", code, resp)
	}
	if resp.Status != "ready" {
		t.Fatalf("expected ready status, got %q", resp.Status)
	}
	if resp.Components["db_write"].Status != "ok" {
		t.Fatalf("expected db_write ok, got %+v", resp.Components)
	}
	if resp.Components["db_read"].Status != "ok" {
		t.Fatalf("expected db_read ok, got %+v", resp.Components)
	}
}

func TestReady_503WhenDatabaseClosed(t *testing.T) {
	database := openReadyTestDB(t)
	targets := db.DBStatsTargets(database)
	for _, target := range targets {
		_ = target.DB.Close()
	}
	original := readyDBProvider
	readyDBProvider = func() *gorm.DB { return database }
	t.Cleanup(func() { readyDBProvider = original })

	code, resp := performReady(t)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", code)
	}
	if resp.Status != "not_ready" {
		t.Fatalf("expected not_ready status, got %q", resp.Status)
	}
	if resp.Components["db_write"].Status != "failed" {
		t.Fatalf("expected db_write failed, got %+v", resp.Components)
	}
}

func TestReady_503WhenDatabaseMissing(t *testing.T) {
	original := readyDBProvider
	readyDBProvider = func() *gorm.DB { return nil }
	t.Cleanup(func() { readyDBProvider = original })

	code, resp := performReady(t)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", code)
	}
	if resp.Components["db"].Status != "failed" {
		t.Fatalf("expected db failed, got %+v", resp.Components)
	}
}

func TestHealth_StableEmptyObject(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/v1/health", Health)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal health response: %v", err)
	}
	if body.Data == nil {
		t.Fatal("expected non-null data object")
	}
}

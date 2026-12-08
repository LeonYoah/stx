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
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
)

type HealthResponse struct {
	ErrorMsg string      `json:"error_msg"`
	Data     interface{} `json:"data"`
}

// Health godoc
// @Tags health
// @Produce json
// @Success 200 {object} HealthResponse
// @Router /api/v1/health [get]
func Health(c *gin.Context) {
	c.JSON(http.StatusOK, HealthResponse{Data: map[string]any{}})
}

const readyCheckTimeout = 2 * time.Second

type readyComponent struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type ReadyResponse struct {
	Status     string                    `json:"status"`
	Components map[string]readyComponent `json:"components"`
}

var readyDBProvider = func() *gorm.DB {
	return db.GetGlobalDB()
}

func checkReadyDB(ctx context.Context) map[string]readyComponent {
	out := map[string]readyComponent{}
	database := readyDBProvider()
	if database == nil {
		out["db"] = readyComponent{Status: "failed", Error: "database not initialized"}
		return out
	}
	targets := db.DBStatsTargets(database)
	if len(targets) == 0 {
		out["db"] = readyComponent{Status: "failed", Error: "database connection unavailable"}
		return out
	}
	allOK := true
	for _, target := range targets {
		pingCtx, cancel := context.WithTimeout(ctx, readyCheckTimeout)
		err := target.DB.PingContext(pingCtx)
		cancel()
		key := "db"
		if target.Name != "stx" {
			key = "db_" + target.Name[len("stx_"):]
		}
		if err != nil {
			allOK = false
			out[key] = readyComponent{Status: "failed", Error: err.Error()}
		} else {
			out[key] = readyComponent{Status: "ok"}
		}
	}
	if !allOK {
		return out
	}
	return out
}

func checkReadyTSDB() readyComponent {
	if !config.Config.Observability.Enabled {
		return readyComponent{Status: "disabled"}
	}
	if embedts.Ready() {
		return readyComponent{Status: "ready"}
	}
	return readyComponent{Status: "unavailable"}
}

// @Tags health
// @Produce json
// @Success 200 {object} HealthResponse
// @Failure 503 {object} HealthResponse
// @Router /api/v1/health/ready [get]
func Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), readyCheckTimeout+time.Second)
	defer cancel()

	components := checkReadyDB(ctx)
	components["tsdb"] = checkReadyTSDB()

	dbReady := true
	for key, component := range components {
		if key == "tsdb" {
			continue
		}
		if component.Status != "ok" {
			dbReady = false
		}
	}

	status := "ready"
	code := http.StatusOK
	if !dbReady {
		status = "not_ready"
		code = http.StatusServiceUnavailable
	}
	c.JSON(code, HealthResponse{
		Data: ReadyResponse{Status: status, Components: components},
	})
}

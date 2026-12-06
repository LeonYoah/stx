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

package selfmetrics

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

const (
	RouteUnmatched = "unmatched"

	namespace = "stx"
	subsystem = "server"
)

var (
	httpDurationBuckets = []float64{0.005, 0.025, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	dbDurationBuckets   = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.5, 1, 2.5, 5}
)

type Metrics struct {
	httpRequests    *prometheus.CounterVec
	httpDuration    *prometheus.HistogramVec
	grpcRequests    *prometheus.CounterVec
	grpcDuration    *prometheus.HistogramVec
	dbQueryDuration prometheus.Histogram
	dbSlowQueries   prometheus.Counter
	dbQueryErrors   prometheus.Counter
	agentsConnected prometheus.GaugeFunc
	buildInfo       prometheus.Gauge
}

func New(version string, agentsConnected func() float64) *Metrics {
	if agentsConnected == nil {
		agentsConnected = func() float64 { return 0 }
	}
	m := &Metrics{
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name: "http_requests_total",
			Help: "Total HTTP requests handled by the STX server, labeled by method, route template and status class.",
		}, []string{"method", "route", "code"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency of the STX server in seconds, excluding SSE / long-poll / health / static routes.",
			Buckets: httpDurationBuckets,
		}, []string{"method", "route"}),
		grpcRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name: "grpc_requests_total",
			Help: "Total gRPC calls handled by the STX agent server, labeled by full method and status code.",
		}, []string{"method", "code"}),
		grpcDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name:    "grpc_request_duration_seconds",
			Help:    "gRPC call latency of the STX agent server in seconds.",
			Buckets: httpDurationBuckets,
		}, []string{"method"}),
		dbQueryDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name:    "db_query_duration_seconds",
			Help:    "SQL query execution latency of the STX server in seconds.",
			Buckets: dbDurationBuckets,
		}),
		dbSlowQueries: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name: "db_slow_queries_total",
			Help: "Total SQL queries exceeding the configured slow threshold.",
		}),
		dbQueryErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name: "db_errors_total",
			Help: "Total SQL execution errors excluding gorm.ErrRecordNotFound.",
		}),
		agentsConnected: prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name: "agents_connected",
			Help: "Number of STX Agents currently holding an online connection to the control plane.",
		}, agentsConnected),
		buildInfo: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace, Subsystem: subsystem,
			Name:        "build_info",
			Help:        "Build information of the STX server; constant 1 with the version label.",
			ConstLabels: prometheus.Labels{"version": version},
		}),
	}
	m.buildInfo.Set(1)
	return m
}

func (m *Metrics) Collectors() []prometheus.Collector {
	return []prometheus.Collector{
		m.httpRequests,
		m.httpDuration,
		m.grpcRequests,
		m.grpcDuration,
		m.dbQueryDuration,
		m.dbSlowQueries,
		m.dbQueryErrors,
		m.agentsConnected,
		m.buildInfo,
	}
}

func (m *Metrics) RecordDBQuery(elapsed time.Duration, err error, slow bool) {
	if m == nil {
		return
	}
	m.dbQueryDuration.Observe(elapsed.Seconds())
	if slow {
		m.dbSlowQueries.Inc()
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		m.dbQueryErrors.Inc()
	}
}

func (m *Metrics) GinMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		route := c.FullPath()
		if route == "" {
			route = RouteUnmatched
		}
		code := statusCodeClass(c.Writer.Status())
		m.httpRequests.WithLabelValues(c.Request.Method, route, code).Inc()

		if observeDuration(c, route) {
			m.httpDuration.WithLabelValues(c.Request.Method, route).Observe(time.Since(start).Seconds())
		}
	}
}

func observeDuration(c *gin.Context, route string) bool {
	if strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream") {
		return false
	}
	switch {
	case strings.HasSuffix(route, "/v1/health"),
		strings.HasSuffix(route, "/events/stream"),
		strings.HasSuffix(route, "/:id/wait"),
		strings.HasSuffix(route, "/agent/download"),
		strings.HasSuffix(route, "/agent/install.sh"),
		strings.HasSuffix(route, "/agent/uninstall.sh"),
		strings.HasSuffix(route, "/agent/assets/stx-java-proxy.jar"),
		strings.Contains(route, "/debug/pprof/"),
		strings.Contains(route, "/swagger/"),
		strings.Contains(route, "/webui"):
		return false
	}
	return true
}

func statusCodeClass(status int) string {
	class := status / 100
	if class >= 2 && class <= 5 {
		return string(rune('0'+class)) + "xx"
	}
	return "other"
}

func (m *Metrics) UnaryServerInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	start := time.Now()
	resp, err := handler(ctx, req)
	m.recordGRPC(info.FullMethod, err, start)
	return resp, err
}

func (m *Metrics) StreamServerInterceptor(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	start := time.Now()
	err := handler(srv, ss)
	m.recordGRPC(info.FullMethod, err, start)
	return err
}

func (m *Metrics) recordGRPC(method string, err error, start time.Time) {
	code := status.Code(err).String()
	m.grpcRequests.WithLabelValues(method, code).Inc()
	m.grpcDuration.WithLabelValues(method).Observe(time.Since(start).Seconds())
}

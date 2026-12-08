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

package otel_trace

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/LeonYoah/stx/internal/config"
)

func TestNewTracerProvider_EndpointPassthrough(t *testing.T) {
	if config.Config == nil {
		t.Skip("config not initialised")
	}
	previous := config.Config.Telemetry.Endpoint
	config.Config.Telemetry.Endpoint = "127.0.0.1:4317"
	t.Cleanup(func() { config.Config.Telemetry.Endpoint = previous })

	tp, err := newTracerProvider()
	require.NoError(t, err)
	require.NotNil(t, tp)
	require.NoError(t, tp.Shutdown(context.Background()))
}

func TestNewTracerProvider_EmptyEndpointFallsBackToDefault(t *testing.T) {
	if config.Config == nil {
		t.Skip("config not initialised")
	}
	previous := config.Config.Telemetry.Endpoint
	config.Config.Telemetry.Endpoint = ""
	t.Cleanup(func() { config.Config.Telemetry.Endpoint = previous })

	tp, err := newTracerProvider()
	require.NoError(t, err)
	require.NotNil(t, tp)
	require.NoError(t, tp.Shutdown(context.Background()))
}

func TestBuildOTLPExporterOptions(t *testing.T) {
	require.Empty(t, buildOTLPExporterOptions(""))
	require.Empty(t, buildOTLPExporterOptions("   "))
	require.Len(t, buildOTLPExporterOptions("http://collector:4317/v1/traces"), 1)
	require.Len(t, buildOTLPExporterOptions("https://collector:4317"), 1)
	require.Len(t, buildOTLPExporterOptions("localhost:4317"), 2)
	require.Len(t, buildOTLPExporterOptions("  localhost:4317  "), 2)
}

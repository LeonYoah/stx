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

package config

import "testing"

func TestValidateConfig_ObservabilityDisabled(t *testing.T) {
	c := &configModel{}
	c.Observability.Enabled = false
	if err := validateConfig(c); err != nil {
		t.Fatalf("expected nil error when observability is disabled, got: %v", err)
	}
}

func TestValidateConfig_EmptyExternalURLAllowed(t *testing.T) {
	c := &configModel{}
	c.Observability.Enabled = true
	fillEmbeddedObservabilityDefaults(c)

	if err := validateConfig(c); err != nil {
		t.Fatalf("expected nil error when app.external_url is empty, got: %v", err)
	}
}

func TestValidateConfig_InvalidExternalAndPublicURL(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(c *configModel)
	}{
		{
			name: "invalid external_url scheme",
			mutate: func(c *configModel) {
				c.App.ExternalURL = "ftp://stx.example.com"
			},
		},
		{
			name: "external_url missing host",
			mutate: func(c *configModel) {
				c.App.ExternalURL = "http://"
			},
		},
		{
			name: "invalid public_url scheme",
			mutate: func(c *configModel) {
				c.App.PublicURL = "stx.example.com:17800"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &configModel{}
			c.Observability.Enabled = false
			tc.mutate(c)
			if err := validateConfig(c); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func fillEmbeddedObservabilityDefaults(c *configModel) {
	c.Observability.Storage.Dir = "data/tsdb"
	c.Observability.ScrapeInterval = "15s"
	c.Observability.EvalInterval = "15s"
	c.Observability.QueryTimeout = "8s"
	c.Observability.MaxSamples = 10000000
	c.Observability.SampleLimit = 50000
}

func TestValidateConfig_RemoteObservabilityHappyPath(t *testing.T) {
	c := &configModel{}
	c.App.ExternalURL = "https://stx.example.com"
	c.Observability.Enabled = true
	fillEmbeddedObservabilityDefaults(c)

	if err := validateConfig(c); err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
}

func TestValidateConfig_EmbeddedObservabilityInvalid(t *testing.T) {
	newValid := func() *configModel {
		c := &configModel{}
		c.App.ExternalURL = "https://stx.example.com"
		c.Observability.Enabled = true
		fillEmbeddedObservabilityDefaults(c)
		return c
	}

	cases := []struct {
		name   string
		mutate func(c *configModel)
	}{
		{"empty storage dir", func(c *configModel) { c.Observability.Storage.Dir = " " }},
		{"bad retention", func(c *configModel) { c.Observability.Storage.Retention = "abc" }},
		{"negative retention", func(c *configModel) { c.Observability.Storage.Retention = "-1d" }},
		{"negative max_size", func(c *configModel) { c.Observability.Storage.MaxSize = -1 }},
		{"bad scrape interval", func(c *configModel) { c.Observability.ScrapeInterval = "x" }},
		{"zero eval interval", func(c *configModel) { c.Observability.EvalInterval = "0s" }},
		{"bad query timeout", func(c *configModel) { c.Observability.QueryTimeout = "soon" }},
		{"negative max_samples", func(c *configModel) { c.Observability.MaxSamples = -1 }},
		{"negative sample_limit", func(c *configModel) { c.Observability.SampleLimit = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newValid()
			tc.mutate(c)
			if err := validateConfig(c); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestValidateConfig_PprofDisabledIgnoresAddr(t *testing.T) {
	c := &configModel{}
	c.App.Pprof.Enabled = false
	c.App.Pprof.Addr = "not-a-bind-address"
	if err := validateConfig(c); err != nil {
		t.Fatalf("disabled pprof should skip addr checks: %v", err)
	}
}

func TestValidateConfig_PprofEnabledRequiresHostPort(t *testing.T) {
	c := &configModel{}
	c.App.Pprof.Enabled = true
	c.App.Pprof.Addr = "6060"
	if err := validateConfig(c); err == nil {
		t.Fatal("expected error for pprof addr without host:port")
	}
	c.App.Pprof.Addr = "127.0.0.1:6060"
	if err := validateConfig(c); err != nil {
		t.Fatalf("valid pprof addr: %v", err)
	}
}

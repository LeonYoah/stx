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

package sync

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const engineHTTPSinkMissing = `sync: submit job failed: status=500 body={"status":"fail","message":"FactoryException: ErrorCode:[API-06], ErrorDescription:[Factory initialize failed] - Unable to create a sink for identifier 'Http'."}`

func TestClassifyEngineSubmitError(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantType   string
		wantIdent  string
		wantMissed bool
	}{
		{name: "http sink", err: errors.New(engineHTTPSinkMissing), wantType: "sink", wantIdent: "Http", wantMissed: true},
		{name: "source", err: errors.New("body=Unable to create a source for identifier 'MySQL-CDC'."), wantType: "source", wantIdent: "MySQL-CDC", wantMissed: true},
		{name: "transform mixed case", err: errors.New("unable to create a Transform for identifier 'Sql'"), wantType: "transform", wantIdent: "Sql", wantMissed: true},
		{name: "caused by plugin not found", err: errors.New("Unable to create a sink for identifier 'Http'. | caused by: RuntimeException: Plugin PluginIdentifier{engineType='seatunnel', pluginType='sink', pluginName='Http'} not found."), wantType: "sink", wantIdent: "Http", wantMissed: true},
		{name: "caused by factory discovery miss", err: errors.New("Unable to create a source for identifier 'MySQL-CDC'. Caused by: FactoryException: Could not find any factory for identifier 'MySQL-CDC' that implements 'TableSourceFactory' in the classpath."), wantType: "source", wantIdent: "MySQL-CDC", wantMissed: true},

		{name: "caused by jdbc unreachable", err: errors.New("Source[0]-MySQL-CDC official tablePath resolution failed: FactoryException: ErrorCode:[API-06], ErrorDescription:[Factory initialize failed] - Unable to create a source for identifier 'MySQL-CDC'. | caused by: CatalogException: ErrorCode:[API-03], ErrorDescription:[Catalog initialize failed] - Failed connecting to the configured JDBC URL via JDBC.")},
		{name: "caused by catalog table miss", err: errors.New("Unable to create a source for identifier 'MySQL-CDC'. | caused by: SeaTunnelException: Can not find catalog table with factoryId [MySQL]")},
		{name: "other failure", err: errors.New("sync: submit job failed: status=500 body=plugin not found")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyEngineSubmitError(tc.err)
			if !tc.wantMissed {
				if got != tc.err {
					t.Fatalf("non-matching errors must be returned unchanged, got %v", got)
				}
				return
			}
			var missing *ConnectorMissingError
			if !errors.As(got, &missing) {
				t.Fatalf("want ConnectorMissingError, got %T %v", got, got)
			}
			if missing.PluginType != tc.wantType || missing.Identifier != tc.wantIdent {
				t.Fatalf("got type=%q ident=%q", missing.PluginType, missing.Identifier)
			}
			if !errors.Is(got, ErrConnectorMissing) || syncErrorCode(got) != ErrorCodeConnectorMissing {
				t.Fatalf("errors.Is / error code must match connector missing")
			}
			if !strings.Contains(got.Error(), tc.err.Error()) {
				t.Fatalf("raw engine message must be kept for troubleshooting: %s", got.Error())
			}
		})
	}
}

func TestClassifyEngineSubmitErrorKeepsUnknownOutcome(t *testing.T) {

	unknown := newEngineCallUnknownError(errors.New(engineHTTPSinkMissing), "v2", "http://engine:8080", "http://engine:8080/submit-job")
	if got := classifyEngineSubmitError(unknown); got != unknown {
		t.Fatalf("unknown outcome must be returned unchanged, got %v", got)
	}
	if classifyEngineSubmitError(nil) != nil {
		t.Fatal("nil must stay nil")
	}
}

func TestSubmitConnectorMissingMapsToConflict(t *testing.T) {
	service, engine, task := newOutcomeTestService(t, nil)
	engine.submitErr = errors.New(engineHTTPSinkMissing)
	_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
	if !errors.Is(err, ErrConnectorMissing) {
		t.Fatalf("submit must surface ErrConnectorMissing, got %v", err)
	}
	if status := (&Handler{}).getStatusCodeForError(err); status != http.StatusConflict {
		t.Fatalf("status = %d, want 409", status)
	}
}

type stubInstalledPlugins struct {
	names []string
	err   error
}

func (s stubInstalledPlugins) ListInstalledPluginNames(context.Context, uint) ([]string, error) {
	return s.names, s.err
}

func TestSubmitInstalledConnectorMapsToInitFailed(t *testing.T) {
	service, engine, task := newOutcomeTestService(t, nil)
	service.SetInstalledPluginProvider(stubInstalledPlugins{names: []string{"cdc-mysql", "jdbc"}})

	engine.submitErr = errors.New("body=Unable to create a source for identifier 'MySQL-CDC'.")
	_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
	if !errors.Is(err, ErrConnectorInitFailed) {
		t.Fatalf("installed connector must surface ErrConnectorInitFailed, got %v", err)
	}
	if errors.Is(err, ErrConnectorMissing) {
		t.Fatal("installed connector must not be reported as missing")
	}
	if syncErrorCode(err) != ErrorCodeConnectorInitFailed {
		t.Fatalf("error code = %q, want %q", syncErrorCode(err), ErrorCodeConnectorInitFailed)
	}
	if status := (&Handler{}).getStatusCodeForError(err); status != http.StatusConflict {
		t.Fatalf("status = %d, want 409", status)
	}
}

func TestSubmitUninstalledConnectorStaysMissing(t *testing.T) {
	service, engine, task := newOutcomeTestService(t, nil)
	service.SetInstalledPluginProvider(stubInstalledPlugins{names: []string{"jdbc"}})
	engine.submitErr = errors.New(engineHTTPSinkMissing)
	_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
	if !errors.Is(err, ErrConnectorMissing) {
		t.Fatalf("uninstalled connector must stay ErrConnectorMissing, got %v", err)
	}
}

func TestConnectorIdentifierInstalled(t *testing.T) {
	names := []string{"cdc-mysql", "jdbc", "http-feishu"}
	cases := []struct {
		identifier string
		want       bool
	}{
		{"MySQL-CDC", true},
		{"Jdbc", true},
		{"Http", false},
		{"feishu", false},
		{"Http-Feishu", true},
		{"MySQL-CDC-Extra", false},
	}
	for _, tc := range cases {
		if got := connectorIdentifierInstalled(tc.identifier, names); got != tc.want {
			t.Fatalf("identifier %q installed = %v, want %v", tc.identifier, got, tc.want)
		}
	}
}

type stubK8sVersionProvider struct {
	isK8s bool
}

func (p stubK8sVersionProvider) GetClusterVersion(context.Context, uint) (string, error) {
	return "3.1.0", nil
}

func (p stubK8sVersionProvider) IsKubernetesCluster(context.Context, uint) bool {
	return p.isK8s
}

func TestSubmitBuiltinAndK8sConnectorErrorsDoNotMisclassifyAsMissing(t *testing.T) {
	t.Run("builtin connector bare API-06 maps to init failed even without plugin list", func(t *testing.T) {
		for _, spec := range []struct {
			ident string
			kind  string
		}{
			{ident: "FakeSource", kind: "source"},
			{ident: "Console", kind: "sink"},
			{ident: "Assert", kind: "sink"},
		} {
			service, engine, task := newOutcomeTestService(t, nil)
			engine.submitErr = errors.New("sync: submit job failed: status=500 body={\"status\":\"fail\",\"message\":\"FactoryException: ErrorCode:[API-06], ErrorDescription:[Factory initialize failed] - Unable to create a " + spec.kind + " for identifier '" + spec.ident + "'.\"}")
			_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
			if !errors.Is(err, ErrConnectorInitFailed) {
				t.Fatalf("%s: want ErrConnectorInitFailed, got %v", spec.ident, err)
			}
			if errors.Is(err, ErrConnectorMissing) {
				t.Fatalf("%s: must not report ErrConnectorMissing", spec.ident)
			}
		}
	})

	t.Run("k8s cluster with empty installed plugins maps bare API-06 to init failed", func(t *testing.T) {
		service, engine, task := newOutcomeTestService(t, nil)
		service.SetClusterVersionProvider(stubK8sVersionProvider{isK8s: true})
		service.SetInstalledPluginProvider(stubInstalledPlugins{names: nil})
		engine.submitErr = errors.New("sync: submit job failed: status=500 body={\"status\":\"fail\",\"message\":\"FactoryException: ErrorCode:[API-06], ErrorDescription:[Factory initialize failed] - Unable to create a source for identifier 'Jdbc'.\"}")
		_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
		if !errors.Is(err, ErrConnectorInitFailed) {
			t.Fatalf("k8s bare API-06 must map to ErrConnectorInitFailed, got %v", err)
		}
		if errors.Is(err, ErrConnectorMissing) {
			t.Fatal("k8s bare API-06 must not report ErrConnectorMissing")
		}
	})

	t.Run("empty installed plugin list on bare API-06 maps to init failed", func(t *testing.T) {
		service, engine, task := newOutcomeTestService(t, nil)
		service.SetInstalledPluginProvider(stubInstalledPlugins{names: []string{}})
		engine.submitErr = errors.New(engineHTTPSinkMissing)
		_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
		if !errors.Is(err, ErrConnectorInitFailed) {
			t.Fatalf("empty installed plugins bare API-06 must map to ErrConnectorInitFailed, got %v", err)
		}
	})

	t.Run("option rule validation error passes through without missing classification", func(t *testing.T) {
		service, engine, task := newOutcomeTestService(t, nil)
		service.SetClusterVersionProvider(stubK8sVersionProvider{isK8s: true})
		raw := errors.New("FactoryException: ErrorCode:[API-06] - Unable to create a source for identifier 'FakeSource'. OptionValidationException: int.min must <= int.max")
		engine.submitErr = raw
		_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
		if err != raw {
			t.Fatalf("option validation error must pass through unchanged, got %v", err)
		}
		if errors.Is(err, ErrConnectorMissing) {
			t.Fatal("option validation error must not report ErrConnectorMissing")
		}
	})

	t.Run("explicit caused by plugin not found stays missing", func(t *testing.T) {
		service, engine, task := newOutcomeTestService(t, nil)
		service.SetClusterVersionProvider(stubK8sVersionProvider{isK8s: true})
		service.SetInstalledPluginProvider(stubInstalledPlugins{names: []string{}})
		engine.submitErr = errors.New("Unable to create a source for identifier 'Iceberg'. | caused by: RuntimeException: Plugin PluginIdentifier{engineType='seatunnel', pluginType='source', pluginName='Iceberg'} not found.")
		_, err := service.SubmitTaskWithOptions(context.Background(), task.ID, 1, &SubmitOptions{})
		if !errors.Is(err, ErrConnectorMissing) {
			t.Fatalf("explicit plugin not found must stay ErrConnectorMissing, got %v", err)
		}
	})
}

func TestClassifyPreviewSinkIncompatibleError(t *testing.T) {
	samples := []string{
		"java.lang.NoSuchMethodError: 'void io.github.leonyoah.stx.preview.StxPreviewSink.<init>()'",
		"java.lang.UnsupportedClassVersionError: io/github/leonyoah/stx/preview/StxPreviewSink has been compiled by a more recent version",
		"Unable to create a sink for identifier 'StxPreview' | caused by: java.lang.AbstractMethodError: SupportSchemaEvolutionSink",
	}
	for _, sample := range samples {
		got := classifyEngineSubmitError(errors.New(sample))
		if !errors.Is(got, ErrPreviewSinkIncompatible) {
			t.Fatalf("sample %q: expected ErrPreviewSinkIncompatible, got %v", sample, got)
		}
		if code := syncErrorCode(got); code != ErrorCodePreviewSinkIncompatible {
			t.Fatalf("sample %q: expected code %q, got %q", sample, ErrorCodePreviewSinkIncompatible, code)
		}
	}

	nonPreview := classifyEngineSubmitError(errors.New("java.lang.NoSuchMethodError: com.example.OtherPlugin.run()"))
	if errors.Is(nonPreview, ErrPreviewSinkIncompatible) {
		t.Fatalf("non-preview error should not classify as ErrPreviewSinkIncompatible: %v", nonPreview)
	}
}


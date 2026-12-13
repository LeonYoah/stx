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

package stx

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"gopkg.in/yaml.v3"
)

type chartRule struct {
	APIGroups     []string `yaml:"apiGroups"`
	Resources     []string `yaml:"resources"`
	ResourceNames []string `yaml:"resourceNames,omitempty"`
	Verbs         []string `yaml:"verbs"`
}

type chartDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules    []chartRule `yaml:"rules"`
	Subjects []struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
}

func renderChart(t *testing.T, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm binary not available")
	}
	base := []string{"template", "stx", ".", "-n", "stx"}
	out, err := exec.Command("helm", append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	return string(out)
}

func parseDocs(t *testing.T, body string) []chartDoc {
	t.Helper()
	var docs []chartDoc
	for _, part := range strings.Split(body, "\n---") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var d chartDoc
		if err := yaml.Unmarshal([]byte(part), &d); err != nil {
			t.Fatalf("unmarshal doc: %v\n%s", err, part)
		}
		docs = append(docs, d)
	}
	return docs
}

func expectedRules(t *testing.T, opts k8s.MinimalRBACOptions) []chartRule {
	t.Helper()
	rendered := k8s.RenderMinimalRBACYAMLWithOptions("ns-target", "stx-sa", opts)
	for _, d := range parseDocs(t, rendered) {
		if d.Kind == "Role" {
			return d.Rules
		}
	}
	t.Fatal("no Role doc in RenderMinimalRBACYAMLWithOptions output")
	return nil
}

func rolesOf(docs []chartDoc) []chartDoc {
	var out []chartDoc
	for _, d := range docs {
		if d.Kind == "Role" {
			out = append(out, d)
		}
	}
	return out
}

func bindingsOf(docs []chartDoc) []chartDoc {
	var out []chartDoc
	for _, d := range docs {
		if d.Kind == "RoleBinding" {
			out = append(out, d)
		}
	}
	return out
}

func TestChartRBACMatchesGoMinimalRules(t *testing.T) {
	out := renderChart(t, "--set", "rbac.targetNamespaces={seatunnel-e2e-session,stx-team}")
	if strings.Contains(out, "pods/proxy") || strings.Contains(out, "services/proxy") {
		t.Fatal("rendered chart must not contain proxy subresources")
	}
	docs := parseDocs(t, out)
	var managerRoles []chartDoc
	var selfReaderRole *chartDoc
	for i := range docs {
		if docs[i].Kind != "Role" {
			continue
		}
		if strings.HasSuffix(docs[i].Metadata.Name, "-self-service-reader") {
			selfReaderRole = &docs[i]
			continue
		}
		managerRoles = append(managerRoles, docs[i])
	}
	if len(managerRoles) != 2 {
		t.Fatalf("expected 2 manager Roles, got %d", len(managerRoles))
	}
	want := expectedRules(t, k8s.MinimalRBACOptions{IncludeDeleteRules: true})
	nss := map[string]bool{}
	for _, r := range managerRoles {
		nss[r.Metadata.Namespace] = true
		if !reflect.DeepEqual(r.Rules, want) {
			t.Fatalf("role %s/%s rules mismatch with RenderMinimalRBACYAMLWithOptions default allowDelete=true", r.Metadata.Namespace, r.Metadata.Name)
		}
	}
	if !nss["seatunnel-e2e-session"] || !nss["stx-team"] {
		t.Fatalf("expected roles in both target namespaces, got %v", nss)
	}
	if selfReaderRole == nil || selfReaderRole.Metadata.Namespace != "stx" {
		t.Fatalf("expected self-service-reader role in release namespace stx, got %+v", selfReaderRole)
	}
	if len(selfReaderRole.Rules) != 1 ||
		!reflect.DeepEqual(selfReaderRole.Rules[0].Resources, []string{"services"}) ||
		!reflect.DeepEqual(selfReaderRole.Rules[0].Verbs, []string{"get"}) {
		t.Fatalf("unexpected self-service-reader rules: %+v", selfReaderRole.Rules)
	}
	for _, b := range bindingsOf(docs) {
		if len(b.Subjects) != 1 || b.Subjects[0].Kind != "ServiceAccount" || b.Subjects[0].Namespace != "stx" {
			t.Fatalf("RoleBinding subject must be the release-namespace ServiceAccount: %+v", b.Subjects)
		}
	}

	noDeleteOut := renderChart(t, "--set", "rbac.allowDelete=false")
	noDeleteRoles := rolesOf(parseDocs(t, noDeleteOut))
	if len(noDeleteRoles) != 1 {
		t.Fatalf("expected 1 Role when allowDelete=false, got %d", len(noDeleteRoles))
	}
	wantMinimal := expectedRules(t, k8s.MinimalRBACOptions{})
	if !reflect.DeepEqual(noDeleteRoles[0].Rules, wantMinimal) {
		t.Fatal("role rules mismatch with RenderMinimalRBACYAMLWithOptions when rbac.allowDelete=false")
	}
}

func TestChartRBACOptionalBlocks(t *testing.T) {
	out := renderChart(t,
		"--set", "rbac.allowDelete=true",
		"--set", "rbac.allowSecrets=true",
		"--set", "rbac.allowApplication=true",
	)
	if strings.Contains(out, "pods/proxy") || strings.Contains(out, "services/proxy") {
		t.Fatal("rendered chart must not contain proxy subresources")
	}
	roles := rolesOf(parseDocs(t, out))
	if len(roles) != 1 {
		t.Fatalf("expected 1 Role for release namespace, got %d", len(roles))
	}
	want := expectedRules(t, k8s.MinimalRBACOptions{
		IncludeDeleteRules:    true,
		IncludeSecretRules:    true,
		IncludeAppSubmitRules: true,
	})
	if !reflect.DeepEqual(roles[0].Rules, want) {
		t.Fatal("role rules mismatch with RenderMinimalRBACYAMLWithOptions full options")
	}
}

func findDocMap(t *testing.T, body, kind, name string) map[string]interface{} {
	t.Helper()
	for _, part := range strings.Split(body, "\n---") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var m map[string]interface{}
		if err := yaml.Unmarshal([]byte(part), &m); err != nil {
			t.Fatalf("unmarshal doc: %v\n%s", err, part)
		}
		if m["kind"] != kind {
			continue
		}
		meta, _ := m["metadata"].(map[string]interface{})
		if meta != nil && meta["name"] == name {
			return m
		}
	}
	return nil
}

func dig(v interface{}, keys ...string) interface{} {
	for _, k := range keys {
		m, ok := v.(map[string]interface{})
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func podSpecOf(t *testing.T, doc map[string]interface{}) map[string]interface{} {
	t.Helper()
	s, ok := dig(doc, "spec", "template", "spec").(map[string]interface{})
	if !ok {
		t.Fatalf("doc %v has no spec.template.spec", doc["metadata"])
	}
	return s
}

func containerOf(t *testing.T, podSpec map[string]interface{}, field string) map[string]interface{} {
	t.Helper()
	list, _ := podSpec[field].([]interface{})
	if len(list) == 0 {
		t.Fatalf("pod spec has no %s", field)
	}
	c, _ := list[0].(map[string]interface{})
	if c == nil {
		t.Fatalf("%s[0] is not a map", field)
	}
	return c
}

func envMapOf(t *testing.T, container map[string]interface{}) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, e := range container["env"].([]interface{}) {
		em, _ := e.(map[string]interface{})
		if em == nil {
			continue
		}
		name, _ := em["name"].(string)
		if v, ok := em["value"].(string); ok {
			out[name] = v
		} else if ref := dig(em, "valueFrom", "secretKeyRef"); ref != nil {
			rm, _ := ref.(map[string]interface{})
			out[name] = fmt.Sprintf("secret:%s/%s", rm["name"], rm["key"])
		}
	}
	return out
}

func mountsOf(t *testing.T, container map[string]interface{}) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range container["volumeMounts"].([]interface{}) {
		mm, _ := m.(map[string]interface{})
		if mm == nil {
			continue
		}
		path, _ := mm["mountPath"].(string)
		sub, _ := mm["subPath"].(string)
		out[path] = sub
	}
	return out
}

func pvcStorageOf(t *testing.T, doc map[string]interface{}) string {
	t.Helper()
	storage, _ := dig(doc, "spec", "resources", "requests", "storage").(string)
	return storage
}

func renderChartErr(t *testing.T, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm binary not available")
	}
	base := []string{"template", "stx", ".", "-n", "stx"}
	out, err := exec.Command("helm", append(base, args...)...).CombinedOutput()
	return string(out), err
}

func assertDataMounts(t *testing.T, mounts map[string]string) {
	t.Helper()
	want := map[string]string{
		"/opt/stx/data":         "",
		"/opt/stx/lib/packages": "lib/packages",
		"/opt/stx/lib/plugins":  "lib/plugins",
		"/opt/stx/logs":         "logs",
	}
	for path, sub := range want {
		got, ok := mounts[path]
		if !ok {
			t.Fatalf("missing mount %s, got %v", path, mounts)
		}
		if got != sub {
			t.Fatalf("mount %s subPath = %q, want %q", path, got, sub)
		}
	}
	if _, ok := mounts["/opt/stx/lib"]; ok {
		t.Fatalf("bare /opt/stx/lib mount must not exist (image-bundled assets), got %v", mounts)
	}
}

func TestChartPersistenceMounts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		workload string
	}{
		{"split", nil, "stx-backend"},
		{"all-in-one", []string{"--set", "allInOne.enabled=true"}, "stx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := renderChart(t, tc.args...)
			dep := findDocMap(t, body, "Deployment", tc.workload)
			if dep == nil {
				t.Fatalf("Deployment %s not found", tc.workload)
			}
			podSpec := podSpecOf(t, dep)
			assertDataMounts(t, mountsOf(t, containerOf(t, podSpec, "containers")))
			for _, v := range podSpec["volumes"].([]interface{}) {
				vm, _ := v.(map[string]interface{})
				if vm["name"] == "lib" {
					t.Fatal("lib emptyDir volume must not exist")
				}
			}
			pvc := findDocMap(t, body, "PersistentVolumeClaim", "stx-data")
			if pvc == nil {
				t.Fatal("PVC stx-data not found")
			}
			if got := pvcStorageOf(t, pvc); got != "50Gi" {
				t.Fatalf("PVC size = %q, want 50Gi", got)
			}
		})
	}
}

func TestChartBuiltinMySQL(t *testing.T) {
	body := renderChart(t)
	for kind, name := range map[string]string{
		"StatefulSet":           "stx-mysql",
		"Service":               "stx-mysql",
		"Secret":                "stx-mysql",
		"PersistentVolumeClaim": "stx-mysql-data",
	} {
		if findDocMap(t, body, kind, name) == nil {
			t.Fatalf("%s %s not rendered by default", kind, name)
		}
	}
	svc := findDocMap(t, body, "Service", "stx-mysql")
	ports := dig(svc, "spec", "ports").([]interface{})
	if dig(ports[0], "port") != 3306 {
		t.Fatalf("mysql service port = %v, want 3306", ports[0])
	}
	sec := findDocMap(t, body, "Secret", "stx-mysql")
	data, _ := sec["data"].(map[string]interface{})
	if _, ok := data["root-password"]; !ok {
		t.Fatal("mysql secret missing root-password")
	}
	if _, ok := data["password"]; !ok {
		t.Fatal("mysql secret missing password")
	}
	podSpec := podSpecOf(t, findDocMap(t, body, "StatefulSet", "stx-mysql"))
	mysqlContainer := containerOf(t, podSpec, "containers")
	if got := mysqlContainer["image"]; got != "mysql:8.4" {
		t.Fatalf("default mysql image = %v, want mysql:8.4", got)
	}
	mysqlMounts := mountsOf(t, mysqlContainer)
	if mysqlMounts["/var/lib/mysql"] != "mysql" {
		t.Fatalf("mysql /var/lib/mysql subPath = %q, want mysql", mysqlMounts["/var/lib/mysql"])
	}
	env := envMapOf(t, mysqlContainer)
	if env["MYSQL_ROOT_PASSWORD"] != "secret:stx-mysql/root-password" || env["MYSQL_PASSWORD"] != "secret:stx-mysql/password" {
		t.Fatalf("mysql env secret refs wrong: %v", env)
	}
	if env["MYSQL_DATABASE"] != "stx" || env["MYSQL_USER"] != "stx" {
		t.Fatalf("mysql env db/user wrong: %v", env)
	}
	bePod := podSpecOf(t, findDocMap(t, body, "Deployment", "stx-backend"))
	beEnv := envMapOf(t, containerOf(t, bePod, "containers"))
	want := map[string]string{
		"STX_DATABASE_TYPE":     "mysql",
		"STX_DATABASE_HOST":     "stx-mysql",
		"STX_DATABASE_PORT":     "3306",
		"STX_DATABASE_DATABASE": "stx",
		"STX_DATABASE_USERNAME": "stx",
		"STX_DATABASE_PASSWORD": "secret:stx-mysql/password",
	}
	for k, v := range want {
		if beEnv[k] != v {
			t.Fatalf("backend env %s = %q, want %q", k, beEnv[k], v)
		}
	}
	inits, _ := bePod["initContainers"].([]interface{})
	if len(inits) != 1 {
		t.Fatalf("expected 1 initContainer for built-in mysql, got %d", len(inits))
	}
	if dig(inits[0], "name") != "wait-for-mysql" {
		t.Fatalf("initContainer name = %v, want wait-for-mysql", dig(inits[0], "name"))
	}
}

func TestChartSQLiteOptOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"database.type=sqlite", []string{"--set", "database.type=sqlite"}},
		{"mysql.enabled=false", []string{"--set", "mysql.enabled=false"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := renderChart(t, tc.args...)
			if findDocMap(t, body, "StatefulSet", "stx-mysql") != nil {
				t.Fatal("sqlite mode must not render stx-mysql StatefulSet")
			}
			if findDocMap(t, body, "StatefulSet", "stx-postgresql") != nil {
				t.Fatal("sqlite mode must not render stx-postgresql StatefulSet")
			}
			bePod := podSpecOf(t, findDocMap(t, body, "Deployment", "stx-backend"))
			beEnv := envMapOf(t, containerOf(t, bePod, "containers"))
			if _, ok := beEnv["STX_DATABASE_TYPE"]; ok {
				t.Fatalf("sqlite mode must not emit STX_DATABASE_TYPE, got %v", beEnv)
			}
			if inits, _ := bePod["initContainers"].([]interface{}); len(inits) != 0 {
				t.Fatalf("sqlite mode must not emit db wait initContainers, got %d", len(inits))
			}
		})
	}
}

func TestChartBuiltinPostgreSQL(t *testing.T) {
	body := renderChart(t, "--set", "postgresql.enabled=true", "--set", "allInOne.enabled=true")
	for kind, name := range map[string]string{
		"StatefulSet":           "stx-postgresql",
		"Service":               "stx-postgresql",
		"Secret":                "stx-postgresql",
		"PersistentVolumeClaim": "stx-postgresql-data",
	} {
		if findDocMap(t, body, kind, name) == nil {
			t.Fatalf("%s %s not rendered", kind, name)
		}
	}
	svc := findDocMap(t, body, "Service", "stx-postgresql")
	ports := dig(svc, "spec", "ports").([]interface{})
	if dig(ports[0], "port") != 5432 {
		t.Fatalf("postgresql service port = %v, want 5432", ports[0])
	}
	sec := findDocMap(t, body, "Secret", "stx-postgresql")
	data, _ := sec["data"].(map[string]interface{})
	if _, ok := data["password"]; !ok {
		t.Fatal("postgresql secret missing password")
	}
	podSpec := podSpecOf(t, findDocMap(t, body, "StatefulSet", "stx-postgresql"))
	env := envMapOf(t, containerOf(t, podSpec, "containers"))
	if env["POSTGRES_PASSWORD"] != "secret:stx-postgresql/password" || env["PGDATA"] != "/var/lib/postgresql/data/pgdata" {
		t.Fatalf("postgresql env wrong: %v", env)
	}
	aioPod := podSpecOf(t, findDocMap(t, body, "Deployment", "stx"))
	aioEnv := envMapOf(t, containerOf(t, aioPod, "containers"))
	want := map[string]string{
		"STX_DATABASE_TYPE":     "postgres",
		"STX_DATABASE_HOST":     "stx-postgresql",
		"STX_DATABASE_PORT":     "5432",
		"STX_DATABASE_PASSWORD": "secret:stx-postgresql/password",
	}
	for k, v := range want {
		if aioEnv[k] != v {
			t.Fatalf("aio env %s = %q, want %q", k, aioEnv[k], v)
		}
	}
	inits, _ := aioPod["initContainers"].([]interface{})
	if len(inits) != 1 {
		t.Fatalf("expected 1 initContainer for built-in postgresql, got %d", len(inits))
	}
	if dig(inits[0], "name") != "wait-for-postgresql" {
		t.Fatalf("initContainer name = %v, want wait-for-postgresql", dig(inits[0], "name"))
	}
}

func TestChartExternalDBPortDefaults(t *testing.T) {
	for _, tc := range []struct{ dbType, port string }{
		{"mysql", "3306"},
		{"postgres", "5432"},
	} {
		body := renderChart(t,
			"--set", "database.type="+tc.dbType,
			"--set", "database.host=db.example.com",
		)
		bePod := podSpecOf(t, findDocMap(t, body, "Deployment", "stx-backend"))
		env := envMapOf(t, containerOf(t, bePod, "containers"))
		if env["STX_DATABASE_PORT"] != tc.port {
			t.Fatalf("type=%s default port = %q, want %q", tc.dbType, env["STX_DATABASE_PORT"], tc.port)
		}
	}
}

func TestChartValidationFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"both builtin", []string{"--set", "mysql.enabled=true", "--set", "postgresql.enabled=true"}, "cannot both be true"},
		{"builtin with external host", []string{"--set", "mysql.enabled=true", "--set", "database.host=db.example.com"}, "must be empty"},
		{"builtin with mismatched type", []string{"--set", "mysql.enabled=true", "--set", "database.type=postgres"}, "sqlite or mysql"},
		{"external postgres without host", []string{"--set", "database.type=postgres"}, "database.host is required"},
		{"external mysql without host when builtin disabled", []string{"--set", "database.type=mysql", "--set", "mysql.enabled=false"}, "database.host is required"},
		{"host without db type", []string{"--set", "database.host=db.example.com"}, "database.type must be mysql or postgres"},
		{"invalid mirror", []string{"--set", "image.mirror=mars"}, "image.mirror"},
		{"invalid locale", []string{"--set", "locale=fr"}, "locale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := renderChartErr(t, tc.args...)
			if err == nil {
				t.Fatalf("expected helm template to fail, output:\n%s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("error output %q does not contain %q", out, tc.want)
			}
		})
	}
}

func matchLabelsOf(t *testing.T, doc map[string]interface{}) map[string]string {
	t.Helper()
	ml := dig(doc, "spec", "selector", "matchLabels")
	out := map[string]string{}
	m, _ := ml.(map[string]interface{})
	for k, v := range m {
		s, _ := v.(string)
		out[k] = s
	}
	return out
}

func isSubset(sub, super map[string]string) bool {
	for k, v := range sub {
		if super[k] != v {
			return false
		}
	}
	return true
}

func TestChartSelectorIsolation(t *testing.T) {
	t.Run("aio selector immutability vs 1.6.0-beta.1", func(t *testing.T) {
		body := renderChart(t, "--set", "allInOne.enabled=true")
		aio := findDocMap(t, body, "Deployment", "stx")
		want := map[string]string{
			"app.kubernetes.io/name":     "stx",
			"app.kubernetes.io/instance": "stx",
		}
		if !reflect.DeepEqual(matchLabelsOf(t, aio), want) {
			t.Fatalf("aio Deployment matchLabels changed (breaks upgrades from 1.6.0-beta.1): %v", matchLabelsOf(t, aio))
		}
		split := renderChart(t)
		be := findDocMap(t, split, "Deployment", "stx-backend")
		beWant := map[string]string{
			"app.kubernetes.io/name":      "stx",
			"app.kubernetes.io/instance":  "stx",
			"app.kubernetes.io/component": "backend",
		}
		if !reflect.DeepEqual(matchLabelsOf(t, be), beWant) {
			t.Fatalf("backend Deployment matchLabels changed: %v", matchLabelsOf(t, be))
		}
	})

	for _, tc := range []struct {
		name   string
		args   []string
		dbName string
	}{
		{"aio+postgresql", []string{"--set", "allInOne.enabled=true", "--set", "postgresql.enabled=true"}, "stx-postgresql"},
		{"aio+mysql", []string{"--set", "allInOne.enabled=true", "--set", "mysql.enabled=true"}, "stx-mysql"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := renderChart(t, tc.args...)
			aioDep := findDocMap(t, body, "Deployment", "stx")
			aioSvc := findDocMap(t, body, "Service", "stx")
			dbSts := findDocMap(t, body, "StatefulSet", tc.dbName)
			dbSvc := findDocMap(t, body, "Service", tc.dbName)
			if aioDep == nil || aioSvc == nil || dbSts == nil || dbSvc == nil {
				t.Fatal("missing aio or db docs")
			}
			dbPodLabels := map[string]string{}
			tl := dig(dbSts, "spec", "template", "metadata", "labels")
			tlm, _ := tl.(map[string]interface{})
			for k, v := range tlm {
				s, _ := v.(string)
				dbPodLabels[k] = s
			}
			aioMatch := matchLabelsOf(t, aioDep)
			if isSubset(aioMatch, dbPodLabels) {
				t.Fatalf("aio Deployment matchLabels %v is a subset of %s pod labels %v", aioMatch, tc.dbName, dbPodLabels)
			}
			svcSel := map[string]string{}
			sel := dig(aioSvc, "spec", "selector")
			selm, _ := sel.(map[string]interface{})
			for k, v := range selm {
				s, _ := v.(string)
				svcSel[k] = s
			}
			if isSubset(svcSel, dbPodLabels) {
				t.Fatalf("aio Service selector %v is a subset of %s pod labels %v", svcSel, tc.dbName, dbPodLabels)
			}
			dbSvcSel := map[string]string{}
			dsel := dig(dbSvc, "spec", "selector")
			dselm, _ := dsel.(map[string]interface{})
			for k, v := range dselm {
				s, _ := v.(string)
				dbSvcSel[k] = s
			}
			if !reflect.DeepEqual(dbSvcSel, dbPodLabels) {
				t.Fatalf("%s Service selector %v != pod labels %v", tc.dbName, dbSvcSel, dbPodLabels)
			}
		})
	}
}

func TestChartGRPCExposureAndIngressAPI(t *testing.T) {
	defaultBody := renderChart(t)
	if findDocMap(t, defaultBody, "Service", "stx-grpc") != nil {
		t.Fatal("default ClusterIP mode must not render dedicated stx-grpc Service")
	}
	defaultBeEnv := envMapOf(t, containerOf(t, podSpecOf(t, findDocMap(t, defaultBody, "Deployment", "stx-backend")), "containers"))
	if defaultBeEnv["STX_HELM_RELEASE"] != "stx" || defaultBeEnv["STX_GRPC_SERVICE_NAME"] != "stx-backend" {
		t.Fatalf("unexpected default helm/grpc env: %v", defaultBeEnv)
	}

	nodePortBody := renderChart(t,
		"--set", "grpc.service.type=NodePort",
		"--set", "grpc.service.nodePort=30890",
		"--set", "grpc.externalAddr=10.0.1.5:30890",
		"--set", "ingress.enabled=true",
		"--set", "ingress.host=stx.example.com",
	)
	grpcSvc := findDocMap(t, nodePortBody, "Service", "stx-grpc")
	if grpcSvc == nil {
		t.Fatal("expected dedicated stx-grpc Service for NodePort")
	}
	if dig(grpcSvc, "spec", "type") != "NodePort" {
		t.Fatalf("stx-grpc type = %v, want NodePort", dig(grpcSvc, "spec", "type"))
	}
	grpcPorts := dig(grpcSvc, "spec", "ports").([]interface{})
	if dig(grpcPorts[0], "nodePort") != 30890 || dig(grpcPorts[0], "port") != 17890 {
		t.Fatalf("unexpected stx-grpc ports: %v", grpcPorts)
	}
	npBeEnv := envMapOf(t, containerOf(t, podSpecOf(t, findDocMap(t, nodePortBody, "Deployment", "stx-backend")), "containers"))
	if npBeEnv["STX_GRPC_SERVICE_NAME"] != "stx-grpc" || npBeEnv["STX_GRPC_EXTERNAL_ADDR"] != "10.0.1.5:30890" {
		t.Fatalf("unexpected NodePort backend env: %v", npBeEnv)
	}

	ing := findDocMap(t, nodePortBody, "Ingress", "stx")
	if ing == nil {
		t.Fatal("expected Ingress stx")
	}
	rules := dig(ing, "spec", "rules").([]interface{})
	paths := dig(rules[0], "http", "paths").([]interface{})
	if len(paths) != 2 {
		t.Fatalf("expected 2 ingress paths (/api and /), got %d", len(paths))
	}
	if dig(paths[0], "path") != "/api" || dig(paths[0], "backend", "service", "name") != "stx-backend" || dig(paths[0], "backend", "service", "port", "number") != 17800 {
		t.Fatalf("unexpected /api ingress path: %v", paths[0])
	}
	if dig(paths[1], "path") != "/" || dig(paths[1], "backend", "service", "name") != "stx-frontend" {
		t.Fatalf("unexpected / ingress path: %v", paths[1])
	}

	lbBody := renderChart(t,
		"--set", "allInOne.enabled=true",
		"--set", "grpc.service.type=LoadBalancer",
		"--set", "grpc.service.annotations.service\\.beta\\.kubernetes\\.io/aws-load-balancer-internal=true",
	)
	lbSvc := findDocMap(t, lbBody, "Service", "stx-grpc")
	if lbSvc == nil || dig(lbSvc, "spec", "type") != "LoadBalancer" {
		t.Fatalf("expected LoadBalancer stx-grpc Service in allInOne mode, got %v", lbSvc)
	}
	if dig(lbSvc, "spec", "selector", "app.kubernetes.io/component") != "all-in-one" {
		t.Fatalf("expected all-in-one selector on stx-grpc, got %v", dig(lbSvc, "spec", "selector"))
	}

	if out, err := renderChartErr(t, "--set", "grpc.service.type=InvalidType"); err == nil || !strings.Contains(out, "grpc.service.type") {
		t.Fatalf("expected invalid grpc.service.type to fail validation, err=%v out=%s", err, out)
	}
}

func TestChartImageMirrorAndOverrides(t *testing.T) {
	cnMySQL := renderChart(t, "--set", "image.mirror=cn", "--set", "image.tag=1.6.0-beta.1")
	beImg := containerOf(t, podSpecOf(t, findDocMap(t, cnMySQL, "Deployment", "stx-backend")), "containers")["image"]
	feImg := containerOf(t, podSpecOf(t, findDocMap(t, cnMySQL, "Deployment", "stx-frontend")), "containers")["image"]
	dbImg := containerOf(t, podSpecOf(t, findDocMap(t, cnMySQL, "StatefulSet", "stx-mysql")), "containers")["image"]
	if beImg != "swr.cn-east-3.myhuaweicloud.com/stx/stx-backend:1.6.0-beta.1" {
		t.Fatalf("cn backend image = %v", beImg)
	}
	if feImg != "swr.cn-east-3.myhuaweicloud.com/stx/stx-frontend:1.6.0-beta.1" {
		t.Fatalf("cn frontend image = %v", feImg)
	}
	if dbImg != "swr.cn-east-3.myhuaweicloud.com/stx/mysql:8.4" {
		t.Fatalf("cn mysql image = %v", dbImg)
	}

	cnPG := renderChart(t, "--set", "image.mirror=cn", "--set", "postgresql.enabled=true")
	if findDocMap(t, cnPG, "StatefulSet", "stx-mysql") != nil {
		t.Fatal("enabling postgresql must automatically disable default built-in mysql")
	}
	pgImg := containerOf(t, podSpecOf(t, findDocMap(t, cnPG, "StatefulSet", "stx-postgresql")), "containers")["image"]
	if pgImg != "swr.cn-east-3.myhuaweicloud.com/stx/postgres:16-alpine" {
		t.Fatalf("cn postgresql image = %v", pgImg)
	}

	overrideBody := renderChart(t,
		"--set", "image.mirror=cn",
		"--set", "image.registry=registry.corp.local/stx",
		"--set", "mysql.image.repository=registry.corp.local/db/mysql",
		"--set", "image.tag=custom",
	)
	if got := containerOf(t, podSpecOf(t, findDocMap(t, overrideBody, "Deployment", "stx-backend")), "containers")["image"]; got != "registry.corp.local/stx/stx-backend:custom" {
		t.Fatalf("explicit registry override failed: %v", got)
	}
	if got := containerOf(t, podSpecOf(t, findDocMap(t, overrideBody, "StatefulSet", "stx-mysql")), "containers")["image"]; got != "registry.corp.local/db/mysql:8.4" {
		t.Fatalf("explicit mysql repository override failed: %v", got)
	}
}

func TestChartWorkloadsInjectTimezone(t *testing.T) {
	splitBody := renderChart(t, "--set", "timezone=UTC")
	for kind, name := range map[string]string{
		"Deployment":  "stx-backend",
		"StatefulSet": "stx-mysql",
	} {
		env := envMapOf(t, containerOf(t, podSpecOf(t, findDocMap(t, splitBody, kind, name)), "containers"))
		if env["TZ"] != "UTC" {
			t.Fatalf("%s %s TZ = %q, want UTC", kind, name, env["TZ"])
		}
	}
	feEnv := envMapOf(t, containerOf(t, podSpecOf(t, findDocMap(t, splitBody, "Deployment", "stx-frontend")), "containers"))
	if feEnv["TZ"] != "UTC" {
		t.Fatalf("Deployment stx-frontend TZ = %q, want UTC", feEnv["TZ"])
	}

	pgAioBody := renderChart(t, "--set", "allInOne.enabled=true", "--set", "postgresql.enabled=true", "--set", "timezone=Asia/Tokyo")
	for kind, name := range map[string]string{
		"Deployment":  "stx",
		"StatefulSet": "stx-postgresql",
	} {
		env := envMapOf(t, containerOf(t, podSpecOf(t, findDocMap(t, pgAioBody, kind, name)), "containers"))
		if env["TZ"] != "Asia/Tokyo" {
			t.Fatalf("%s %s TZ = %q, want Asia/Tokyo", kind, name, env["TZ"])
		}
	}
}

func copyChartDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
	if err != nil {
		t.Fatalf("copy chart dir: %v", err)
	}
}

func renderChartNotes(t *testing.T, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm binary not available")
	}
	tmpChart := filepath.Join(t.TempDir(), "stx")
	copyChartDir(t, ".", tmpChart)
	notesSrc, err := os.ReadFile(filepath.Join(tmpChart, "templates", "NOTES.txt"))
	if err != nil {
		t.Fatalf("read NOTES.txt: %v", err)
	}
	helperTpl := fmt.Sprintf("{{- define \"stx._testNotes\" -}}\n%s\n{{- end -}}\n", string(notesSrc))
	if err := os.WriteFile(filepath.Join(tmpChart, "templates", "_notes_test.tpl"), []byte(helperTpl), 0o644); err != nil {
		t.Fatalf("write _notes_test.tpl: %v", err)
	}
	wrapper := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: notes-render\ndata:\n  notes: |-\n{{- include \"stx._testNotes\" . | nindent 4 }}\n"
	if err := os.WriteFile(filepath.Join(tmpChart, "templates", "notes-render.yaml"), []byte(wrapper), 0o644); err != nil {
		t.Fatalf("write notes-render.yaml: %v", err)
	}
	base := []string{"template", "stx", tmpChart, "-n", "stx", "--show-only", "templates/notes-render.yaml"}
	out, err := exec.Command("helm", append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template notes-render.yaml: %v\n%s", err, out)
	}
	doc := findDocMap(t, string(out), "ConfigMap", "notes-render")
	if doc == nil {
		t.Fatalf("notes-render ConfigMap not found in output:\n%s", string(out))
	}
	notes, _ := dig(doc, "data", "notes").(string)
	return notes
}

func TestChartNotesLocaleAndAccessModes(t *testing.T) {
	zhDefault := renderChartNotes(t)
	for _, want := range []string{"STX 已部署完成", "内置 MySQL", "port-forward", "base64 -d; echo", "前后端分离"} {
		if !strings.Contains(zhDefault, want) {
			t.Fatalf("default zh NOTES missing %q:\n%s", want, zhDefault)
		}
	}

	enNodePort := renderChartNotes(t,
		"--set", "locale=en",
		"--set", "service.type=NodePort",
		"--set", "service.nodePort=30881",
		"--set", "postgresql.enabled=true",
	)
	for _, want := range []string{"STX deployed.", "built-in PostgreSQL", "http://<NodeIP>:30881", "base64 -d; echo"} {
		if !strings.Contains(enNodePort, want) {
			t.Fatalf("en NodePort NOTES missing %q:\n%s", want, enNodePort)
		}
	}
	if strings.Contains(enNodePort, "port-forward") {
		t.Fatalf("NodePort NOTES should not instruct port-forward:\n%s", enNodePort)
	}

	zhIngress := renderChartNotes(t,
		"--set", "ingress.enabled=true",
		"--set", "ingress.host=stx.example.com",
		"--set", "ingress.tls[0].secretName=stx-tls",
		"--set", "database.type=sqlite",
		"--set", "persistence.enabled=false",
	)
	for _, want := range []string{"https://stx.example.com", "SQLite", "emptyDir"} {
		if !strings.Contains(zhIngress, want) {
			t.Fatalf("zh Ingress+emptyDir NOTES missing %q:\n%s", want, zhIngress)
		}
	}

	enLB := renderChartNotes(t,
		"--set", "locale=en",
		"--set", "service.type=LoadBalancer",
		"--set", "grpc.service.type=NodePort",
		"--set", "grpc.externalAddr=10.0.1.5:30890",
	)
	for _, want := range []string{"LoadBalancer", "EXTERNAL-IP", "stx-grpc", "10.0.1.5:30890"} {
		if !strings.Contains(enLB, want) {
			t.Fatalf("en LoadBalancer+gRPC NOTES missing %q:\n%s", want, enLB)
		}
	}
}

func TestChartCreateTargetNamespaces(t *testing.T) {
	defaultOut := renderChart(t, "--set", "rbac.targetNamespaces={seatunnel-a,seatunnel-b}")
	for _, doc := range parseDocs(t, defaultOut) {
		if doc.Kind == "Namespace" {
			t.Fatalf("default createTargetNamespaces=false must not render Namespace %q", doc.Metadata.Name)
		}
	}

	releaseOnlyOut := renderChart(t, "--set", "rbac.createTargetNamespaces=true")
	for _, doc := range parseDocs(t, releaseOnlyOut) {
		if doc.Kind == "Namespace" {
			t.Fatalf("createTargetNamespaces=true must not render release namespace %q", doc.Metadata.Name)
		}
	}

	enabledOut := renderChart(t,
		"--set", "rbac.createTargetNamespaces=true",
		"--set", "rbac.targetNamespaces={stx,seatunnel-a,seatunnel-b,seatunnel-a}",
	)
	var rendered []string
	for _, doc := range parseDocs(t, enabledOut) {
		if doc.Kind != "Namespace" {
			continue
		}
		rendered = append(rendered, doc.Metadata.Name)
		raw := findDocMap(t, enabledOut, "Namespace", doc.Metadata.Name)
		if raw == nil {
			t.Fatalf("failed to load raw Namespace doc %q", doc.Metadata.Name)
		}
		meta, _ := raw["metadata"].(map[string]interface{})
		ann, _ := meta["annotations"].(map[string]interface{})
		if ann["helm.sh/resource-policy"] != "keep" {
			t.Fatalf("Namespace %q must carry helm.sh/resource-policy=keep, got %+v", doc.Metadata.Name, ann)
		}
	}
	want := []string{"seatunnel-a", "seatunnel-b"}
	if !reflect.DeepEqual(rendered, want) {
		t.Fatalf("rendered target namespaces = %v, want %v", rendered, want)
	}

	disabledRBACOut := renderChart(t,
		"--set", "rbac.create=false",
		"--set", "rbac.createTargetNamespaces=true",
		"--set", "rbac.targetNamespaces={seatunnel-a}",
	)
	for _, doc := range parseDocs(t, disabledRBACOut) {
		if doc.Kind == "Namespace" {
			t.Fatalf("rbac.create=false must not render Namespace %q", doc.Metadata.Name)
		}
	}
}

func TestChartExtendedWorkloadAndServiceValues(t *testing.T) {
	splitMySQL := renderChart(t,
		"--set", "service.type=LoadBalancer",
		"--set", "service.annotations.service\\.beta\\.kubernetes\\.io/alibaba-cloud-loadbalancer-address-type=intranet",
		"--set", "podAnnotations.prometheus\\.io/scrape=true",
		"--set", "podLabels.team=data-platform",
		"--set", "backend.extraEnv[0].name=HTTP_PROXY",
		"--set", "backend.extraEnv[0].value=http://proxy.internal:3128",
		"--set", "frontend.extraEnv[0].name=CUSTOM_UI_FLAG",
		"--set", "frontend.extraEnv[0].value=enabled",
		"--set", "backend.podSecurityContext.fsGroup=1000",
		"--set", "backend.securityContext.allowPrivilegeEscalation=false",
		"--set", "frontend.podSecurityContext.runAsNonRoot=true",
		"--set", "frontend.securityContext.readOnlyRootFilesystem=false",
		"--set", "frontend.nodeSelector.role=web",
		"--set", "frontend.tolerations[0].key=web-only",
		"--set", "frontend.tolerations[0].operator=Exists",
		"--set", "persistence.accessModes={ReadWriteMany}",
		"--set", "mysql.persistence.accessModes={ReadWriteOncePod}",
		"--set", "mysql.nodeSelector.role=db",
		"--set", "mysql.podSecurityContext.fsGroup=999",
		"--set", "mysql.securityContext.runAsUser=999",
		"--set", "mysql.auth.existingSecret=corp-mysql",
		"--set", "mysql.auth.passwordKey=app-pass",
		"--set", "mysql.auth.rootPasswordKey=admin-pass",
	)

	feSvc := findDocMap(t, splitMySQL, "Service", "stx-frontend")
	if feSvc == nil {
		t.Fatal("missing stx-frontend Service")
	}
	feSvcAnn := feSvc["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})
	if feSvcAnn["service.beta.kubernetes.io/alibaba-cloud-loadbalancer-address-type"] != "intranet" {
		t.Fatalf("unexpected service.annotations: %+v", feSvcAnn)
	}

	dataPVC := findDocMap(t, splitMySQL, "PersistentVolumeClaim", "stx-data")
	if got := dataPVC["spec"].(map[string]interface{})["accessModes"]; !reflect.DeepEqual(got, []interface{}{"ReadWriteMany"}) {
		t.Fatalf("stx-data accessModes = %#v, want [ReadWriteMany]", got)
	}
	mysqlPVC := findDocMap(t, splitMySQL, "PersistentVolumeClaim", "stx-mysql-data")
	if got := mysqlPVC["spec"].(map[string]interface{})["accessModes"]; !reflect.DeepEqual(got, []interface{}{"ReadWriteOncePod"}) {
		t.Fatalf("stx-mysql-data accessModes = %#v, want [ReadWriteOncePod]", got)
	}

	for _, tc := range []struct {
		kind string
		name string
	}{
		{"Deployment", "stx-backend"},
		{"Deployment", "stx-frontend"},
		{"StatefulSet", "stx-mysql"},
	} {
		doc := findDocMap(t, splitMySQL, tc.kind, tc.name)
		if doc == nil {
			t.Fatalf("missing %s/%s", tc.kind, tc.name)
		}
		spec := doc["spec"].(map[string]interface{})
		matchLabels := spec["selector"].(map[string]interface{})["matchLabels"].(map[string]interface{})
		if _, leaked := matchLabels["team"]; leaked {
			t.Fatalf("%s/%s selector.matchLabels must not contain podLabels: %+v", tc.kind, tc.name, matchLabels)
		}
		tmplMeta := spec["template"].(map[string]interface{})["metadata"].(map[string]interface{})
		if tmplMeta["labels"].(map[string]interface{})["team"] != "data-platform" {
			t.Fatalf("%s/%s missing podLabels.team: %+v", tc.kind, tc.name, tmplMeta["labels"])
		}
		if tmplMeta["annotations"].(map[string]interface{})["prometheus.io/scrape"] != "true" {
			t.Fatalf("%s/%s missing podAnnotations: %+v", tc.kind, tc.name, tmplMeta["annotations"])
		}
	}

	beSpec := findDocMap(t, splitMySQL, "Deployment", "stx-backend")["spec"].(map[string]interface{})["template"].(map[string]interface{})["spec"].(map[string]interface{})
	if beSpec["securityContext"].(map[string]interface{})["fsGroup"] != 1000 {
		t.Fatalf("backend podSecurityContext mismatch: %+v", beSpec["securityContext"])
	}
	beInit := beSpec["initContainers"].([]interface{})[0].(map[string]interface{})
	if beInit["securityContext"].(map[string]interface{})["allowPrivilegeEscalation"] != false {
		t.Fatalf("backend initContainer securityContext mismatch: %+v", beInit["securityContext"])
	}
	beCtr := beSpec["containers"].([]interface{})[0].(map[string]interface{})
	if beCtr["securityContext"].(map[string]interface{})["allowPrivilegeEscalation"] != false {
		t.Fatalf("backend container securityContext mismatch: %+v", beCtr["securityContext"])
	}
	beEnv := envMapOf(t, beCtr)
	if beEnv["HTTP_PROXY"] != "http://proxy.internal:3128" {
		t.Fatalf("backend extraEnv missing HTTP_PROXY: %+v", beEnv)
	}
	if !strings.Contains(splitMySQL, "key: app-pass") || !strings.Contains(splitMySQL, "key: admin-pass") {
		t.Fatalf("expected custom mysql.auth passwordKey/rootPasswordKey in rendered output")
	}

	feSpec := findDocMap(t, splitMySQL, "Deployment", "stx-frontend")["spec"].(map[string]interface{})["template"].(map[string]interface{})["spec"].(map[string]interface{})
	if feSpec["nodeSelector"].(map[string]interface{})["role"] != "web" {
		t.Fatalf("frontend nodeSelector mismatch: %+v", feSpec["nodeSelector"])
	}
	if len(feSpec["tolerations"].([]interface{})) != 1 {
		t.Fatalf("frontend tolerations mismatch: %+v", feSpec["tolerations"])
	}
	feCtr := feSpec["containers"].([]interface{})[0].(map[string]interface{})
	if envMapOf(t, feCtr)["CUSTOM_UI_FLAG"] != "enabled" {
		t.Fatalf("frontend extraEnv missing CUSTOM_UI_FLAG")
	}

	mysqlSpec := findDocMap(t, splitMySQL, "StatefulSet", "stx-mysql")["spec"].(map[string]interface{})["template"].(map[string]interface{})["spec"].(map[string]interface{})
	if mysqlSpec["nodeSelector"].(map[string]interface{})["role"] != "db" {
		t.Fatalf("mysql nodeSelector mismatch: %+v", mysqlSpec["nodeSelector"])
	}
	if mysqlSpec["securityContext"].(map[string]interface{})["fsGroup"] != 999 {
		t.Fatalf("mysql podSecurityContext mismatch: %+v", mysqlSpec["securityContext"])
	}

	aioPG := renderChart(t,
		"--set", "allInOne.enabled=true",
		"--set", "service.annotations.custom/lb=true",
		"--set", "backend.extraEnv[0].name=STX_EXTRA",
		"--set", "backend.extraEnv[0].value=yes",
		"--set", "postgresql.enabled=true",
		"--set", "postgresql.persistence.accessModes={ReadWriteMany}",
		"--set", "postgresql.nodeSelector.role=pg",
		"--set", "postgresql.podSecurityContext.fsGroup=70",
		"--set", "postgresql.securityContext.runAsUser=70",
		"--set", "postgresql.auth.existingSecret=corp-pg",
		"--set", "postgresql.auth.passwordKey=pg-pass",
	)
	aioSvc := findDocMap(t, aioPG, "Service", "stx")
	if aioSvc["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})["custom/lb"] != "true" {
		t.Fatalf("allInOne service.annotations missing: %+v", aioSvc["metadata"])
	}
	pgPVC := findDocMap(t, aioPG, "PersistentVolumeClaim", "stx-postgresql-data")
	if got := pgPVC["spec"].(map[string]interface{})["accessModes"]; !reflect.DeepEqual(got, []interface{}{"ReadWriteMany"}) {
		t.Fatalf("stx-postgresql-data accessModes = %#v, want [ReadWriteMany]", got)
	}
	pgSpec := findDocMap(t, aioPG, "StatefulSet", "stx-postgresql")["spec"].(map[string]interface{})["template"].(map[string]interface{})["spec"].(map[string]interface{})
	if pgSpec["nodeSelector"].(map[string]interface{})["role"] != "pg" {
		t.Fatalf("postgresql nodeSelector mismatch: %+v", pgSpec["nodeSelector"])
	}
	if pgSpec["securityContext"].(map[string]interface{})["fsGroup"] != 70 {
		t.Fatalf("postgresql podSecurityContext mismatch: %+v", pgSpec["securityContext"])
	}
	if !strings.Contains(aioPG, "key: pg-pass") {
		t.Fatal("expected custom postgresql.auth.passwordKey in rendered output")
	}
	aioCtr := findDocMap(t, aioPG, "Deployment", "stx")["spec"].(map[string]interface{})["template"].(map[string]interface{})["spec"].(map[string]interface{})["containers"].([]interface{})[0].(map[string]interface{})
	if envMapOf(t, aioCtr)["STX_EXTRA"] != "yes" {
		t.Fatal("allInOne missing backend.extraEnv STX_EXTRA")
	}
}

func TestChartIngressDerivesPublicAndConsoleURLs(t *testing.T) {
	noIngress := renderChart(t)
	noIngressCtr := containerOf(t, podSpecOf(t, findDocMap(t, noIngress, "Deployment", "stx-backend")), "containers")
	noIngressEnv := envMapOf(t, noIngressCtr)
	if noIngressEnv["STX_EXTERNAL_URL"] != "http://stx-backend.stx.svc.cluster.local:17800" {
		t.Fatalf("unexpected default STX_EXTERNAL_URL: %q", noIngressEnv["STX_EXTERNAL_URL"])
	}
	if _, ok := noIngressEnv["STX_PUBLIC_URL"]; ok {
		t.Fatalf("STX_PUBLIC_URL must not be set when ingress is disabled")
	}
	if _, ok := noIngressEnv["STX_CONSOLE_URL"]; ok {
		t.Fatalf("STX_CONSOLE_URL must not be set when ingress is disabled and app.consoleURL is empty")
	}

	httpIngress := renderChart(t, "--set", "ingress.enabled=true", "--set", "ingress.host=stx.corp.internal")
	httpCtr := containerOf(t, podSpecOf(t, findDocMap(t, httpIngress, "Deployment", "stx-backend")), "containers")
	httpEnv := envMapOf(t, httpCtr)
	if httpEnv["STX_EXTERNAL_URL"] != "http://stx-backend.stx.svc.cluster.local:17800" {
		t.Fatalf("ingress must preserve cluster-internal STX_EXTERNAL_URL, got %q", httpEnv["STX_EXTERNAL_URL"])
	}
	if httpEnv["STX_PUBLIC_URL"] != "http://stx.corp.internal" {
		t.Fatalf("expected HTTP STX_PUBLIC_URL, got %q", httpEnv["STX_PUBLIC_URL"])
	}
	if httpEnv["STX_CONSOLE_URL"] != "http://stx.corp.internal" {
		t.Fatalf("expected derived HTTP STX_CONSOLE_URL, got %q", httpEnv["STX_CONSOLE_URL"])
	}

	tlsOverride := renderChart(t,
		"--set", "ingress.enabled=true",
		"--set", "ingress.host=stx.corp.internal",
		"--set", "ingress.tls[0].secretName=stx-tls",
		"--set", "ingress.tls[0].hosts[0]=stx.corp.internal",
		"--set", "app.consoleURL=https://custom-console.corp.internal",
	)
	tlsCtr := containerOf(t, podSpecOf(t, findDocMap(t, tlsOverride, "Deployment", "stx-backend")), "containers")
	tlsEnv := envMapOf(t, tlsCtr)
	if tlsEnv["STX_PUBLIC_URL"] != "https://stx.corp.internal" {
		t.Fatalf("expected HTTPS STX_PUBLIC_URL, got %q", tlsEnv["STX_PUBLIC_URL"])
	}
	if tlsEnv["STX_CONSOLE_URL"] != "https://custom-console.corp.internal" {
		t.Fatalf("expected explicit app.consoleURL override, got %q", tlsEnv["STX_CONSOLE_URL"])
	}
}

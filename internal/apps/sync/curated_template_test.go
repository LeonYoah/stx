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
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/testutil/dbtest"
)

func newCuratedTestService(t *testing.T) *Service {
	t.Helper()
	database, _ := dbtest.Open(t, dbtest.WithPrefix("sync_curated"))
	if err := database.AutoMigrate(&CuratedTemplate{}); err != nil {
		t.Fatalf("automigrate curated: %v", err)
	}
	return NewService(NewRepository(database))
}

func TestLoadCuratedSeedTemplates(t *testing.T) {
	items, err := loadCuratedSeedTemplates()
	if err != nil {
		t.Fatalf("load seeds: %v", err)
	}
	if len(items) < 25 {
		t.Fatalf("expected curated seeds including combos, got %d", len(items))
	}
	foundHive := false
	foundTransform := false
	foundCombo := false
	comboIDs := map[string]bool{}
	for _, item := range items {
		if item.ID == "sink-hive-kerberos" {
			foundHive = true
		}
		if item.Section == CuratedSectionTransform {
			foundTransform = true
		}
		if item.Section == CuratedSectionCombo {
			foundCombo = true
			comboIDs[item.ID] = true
			if !strings.Contains(item.Content, "env") || !strings.Contains(item.Content, "source") || !strings.Contains(item.Content, "sink") {
				t.Fatalf("combo seed %s missing env/source/sink: %q", item.ID, item.Content[:min(80, len(item.Content))])
			}
		}
		if item.Section == "" || item.Content == "" {
			t.Fatalf("invalid seed %+v", item)
		}
	}
	if !foundHive || !foundTransform || !foundCombo {
		t.Fatalf("missing hive/transform/combo seeds hive=%v transform=%v combo=%v", foundHive, foundTransform, foundCombo)
	}
	requiredCombos := []string{
		"combo-fake-to-console-batch",
		"combo-fake-to-console-streaming",
		"combo-mysql-cdc-to-kafka",
		"combo-jdbc-to-jdbc",
		"combo-multi-table-cdc",
	}
	for _, id := range requiredCombos {
		if !comboIDs[id] {
			t.Fatalf("missing required combo seed %s", id)
		}
	}
	if len(comboIDs) < 13 {
		t.Fatalf("expected at least 13 official recipe combos, got %d", len(comboIDs))
	}
}

func TestParseFourSectionsIncludesAllPresent(t *testing.T) {
	content := `
env {
  job.mode = "BATCH"
}

source {
  Jdbc {
    plugin_output = "src"
  }
}

transform {
  Copy {
    plugin_input = "src"
    plugin_output = "staged"
  }
}

sink {
  Console {
    plugin_input = ["staged"]
  }
}
`
	parsed := parseFourSections(content)
	if len(parsed.Present) != 4 {
		t.Fatalf("present=%v", parsed.Present)
	}
	if !strings.Contains(parsed.Combined, "transform") || !strings.Contains(parsed.Combined, "env") {
		t.Fatalf("combined missing sections: %s", parsed.Combined)
	}
}

func TestCuratedTemplateCRUDAndFork(t *testing.T) {
	service := newCuratedTestService(t)
	ctx := context.Background()
	userID := uint(9)

	list, err := service.ListCuratedTemplates(ctx, &ListCuratedTemplatesRequest{Section: CuratedSectionSource}, userID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if list.Total == 0 {
		t.Fatal("expected builtin sources")
	}

	created, err := service.CreateCuratedTemplate(ctx, &CreateCuratedTemplateRequest{
		Name:    "my-jdbc",
		Section: CuratedSectionSource,
		Content: `Jdbc { plugin_output = "src" password = "{{jdbc_password}}" }`,
	}, userID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Origin != CuratedOriginUser || created.ID == 0 {
		t.Fatalf("unexpected create view %+v", created)
	}

	forked, err := service.ForkCuratedTemplate(ctx, &ForkCuratedTemplateRequest{BuiltinID: "source-fake"}, userID)
	if err != nil {
		t.Fatalf("fork: %v", err)
	}
	if forked.BuiltinID != "" || forked.Origin != CuratedOriginUser || forked.ID == 0 {
		t.Fatalf("unexpected fork %+v", forked)
	}

	name := "fake-copy"
	updated, err := service.UpdateCuratedTemplate(ctx, forked.ID, &UpdateCuratedTemplateRequest{Name: &name}, userID)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != name {
		t.Fatalf("name=%s", updated.Name)
	}

	if err := service.DeleteCuratedTemplate(ctx, created.ID, userID); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

func TestCuratedTemplateForkDescription(t *testing.T) {
	service := newCuratedTestService(t)
	ctx := context.Background()
	const owner = 7
	fork := func(req ForkCuratedTemplateRequest, want string) *CuratedTemplateView {
		t.Helper()
		item, err := service.ForkCuratedTemplate(ctx, &req, owner)
		if err != nil {
			t.Fatal(err)
		}
		if item.Description != want {
			t.Errorf("copy %q: description = %q, want %q", req.Name, item.Description, want)
		}
		return item
	}
	fork(ForkCuratedTemplateRequest{BuiltinID: "sink-console", Name: "new console"}, "")
	for _, tc := range []struct{ description, want string }{
		{"personal", ""},
		{"精选片段 : personal", ""},
		{"精选片段：personal with details", "精选片段：personal with details"},
	} {
		source := fork(ForkCuratedTemplateRequest{BuiltinID: "sink-console", Name: "personal", Description: tc.description}, tc.description)
		fork(ForkCuratedTemplateRequest{ID: source.ID, Name: "renamed"}, tc.want)
	}
}

func TestCuratedTemplateCopiesAreIndependent(t *testing.T) {
	service := newCuratedTestService(t)
	ctx := context.Background()
	const owner = 7
	const builtinID = "source-fake"
	original, err := service.GetCuratedTemplateContentForInsert(ctx, builtinID, owner, 0, 0)
	if err != nil || original == "" {
		t.Fatalf("render builtin: %v", err)
	}
	legacy, err := service.CreateCuratedTemplate(ctx, &CreateCuratedTemplateRequest{
		BuiltinID: builtinID, Name: "legacy", Section: CuratedSectionSource, Content: "legacy content",
	}, owner)
	if err != nil {
		t.Fatal(err)
	}
	copyFrom := func(req ForkCuratedTemplateRequest) *CuratedTemplateView {
		t.Helper()
		item, err := service.ForkCuratedTemplate(ctx, &req, owner)
		if err != nil || item.Origin != CuratedOriginUser || item.BuiltinID != "" || item.ID == 0 {
			t.Fatalf("copy must be a new personal template: %v", err)
		}
		return item
	}
	first := copyFrom(ForkCuratedTemplateRequest{BuiltinID: builtinID})
	modified := "personal content"
	if _, err = service.UpdateCuratedTemplate(ctx, first.ID, &UpdateCuratedTemplateRequest{Content: &modified}, owner); err != nil {
		t.Fatal(err)
	}
	second := copyFrom(ForkCuratedTemplateRequest{BuiltinID: builtinID})
	third := copyFrom(ForkCuratedTemplateRequest{ID: first.ID, Name: "personal copy"})
	if third.Name != "personal copy" || third.Section != first.Section || third.Mode != first.Mode || third.Pattern != first.Pattern {
		t.Fatal("personal copy lost template properties")
	}
	want := map[uint]string{legacy.ID: "legacy content", first.ID: modified, second.ID: strings.TrimSpace(original), third.ID: modified}
	mine, err := service.ListCuratedTemplates(ctx, &ListCuratedTemplatesRequest{Origin: CuratedOriginUser}, owner)
	if err != nil || mine.Total != 4 || len(want) != 4 {
		t.Fatalf("expected four independent personal templates: %v", err)
	}
	for _, item := range mine.Items {
		if item.Origin != CuratedOriginUser || item.BuiltinID != "" || item.Content != want[item.ID] {
			t.Errorf("wrong personal template for id %d", item.ID)
		}
		got, err := service.GetCuratedTemplateContentForInsert(ctx, item.BuiltinID, owner, item.ID, 0)
		if err != nil || got != want[item.ID] {
			t.Errorf("wrong insert for id %d: %v", item.ID, err)
		}
	}
	previous, err := service.ListCuratedTemplates(ctx, &ListCuratedTemplatesRequest{Origin: CuratedOriginOverride}, owner)
	if err != nil || previous.Total != 1 || previous.Items[0].ID != legacy.ID || previous.Items[0].Origin != CuratedOriginUser {
		t.Fatalf("legacy filter did not return the old copy as a personal template: %v", err)
	}
	overrideByBuiltin, err := service.ListCuratedTemplates(ctx, &ListCuratedTemplatesRequest{
		Origin:  CuratedOriginOverride,
		Section: CuratedSectionSource,
		Q:       strings.ToUpper(builtinID),
	}, owner)
	if err != nil || overrideByBuiltin.Total != 1 || overrideByBuiltin.Items[0].ID != legacy.ID || overrideByBuiltin.Items[0].BuiltinID != "" {
		t.Fatalf("legacy override filter by builtin id failed: total=%d err=%v", overrideByBuiltin.Total, err)
	}
	overrideWrongSection, err := service.ListCuratedTemplates(ctx, &ListCuratedTemplatesRequest{
		Origin:  CuratedOriginOverride,
		Section: CuratedSectionSink,
		Q:       builtinID,
	}, owner)
	if err != nil || overrideWrongSection.Total != 0 {
		t.Fatalf("legacy override filter ignored section: total=%d err=%v", overrideWrongSection.Total, err)
	}
	userByBuiltin, err := service.ListCuratedTemplates(ctx, &ListCuratedTemplatesRequest{
		Origin: CuratedOriginUser,
		Q:      builtinID,
	}, owner)
	if err != nil || userByBuiltin.Total != 0 {
		t.Fatalf("origin=user should not match renamed copy by hidden builtin id: total=%d err=%v", userByBuiltin.Total, err)
	}
	for _, origin := range []string{"all", CuratedOriginBuiltin} {
		list, err := service.ListCuratedTemplates(ctx, &ListCuratedTemplatesRequest{Origin: origin, Q: builtinID}, owner)
		if err != nil || list.Total != 1 || list.Items[0].ID != 0 || list.Items[0].BuiltinID != builtinID {
			t.Fatalf("builtin was shadowed in %s: %v", origin, err)
		}
		item := list.Items[0]
		got, err := service.GetCuratedTemplateContentForInsert(ctx, item.BuiltinID, owner, item.ID, 0)
		if err != nil || got != original {
			t.Fatalf("builtin content changed in %s: %v", origin, err)
		}
	}
	if _, err := service.ForkCuratedTemplate(ctx, &ForkCuratedTemplateRequest{ID: first.ID}, owner+1); !errors.Is(err, ErrCuratedTemplatePermissionDenied) {
		t.Fatalf("unexpected permission result: %v", err)
	}
	if _, err := service.GetCuratedTemplateContentForInsert(ctx, "", owner+1, first.ID, 0); !errors.Is(err, ErrCuratedTemplatePermissionDenied) {
		t.Fatalf("unexpected insert permission: %v", err)
	}
	for _, req := range []ForkCuratedTemplateRequest{{}, {BuiltinID: builtinID, ID: first.ID}} {
		if _, err := service.ForkCuratedTemplate(ctx, &req, owner); !errors.Is(err, ErrCuratedTemplateSource) {
			t.Fatalf("expected a single copy source: %v", err)
		}
		if _, err := service.GetCuratedTemplateContentForInsert(ctx, req.BuiltinID, owner, req.ID, 0); !errors.Is(err, ErrCuratedTemplateSource) {
			t.Fatalf("expected a single insert source: %v", err)
		}
	}
}

func TestRewritePluginIOKeysForLegacyOnCuratedInsert(t *testing.T) {
	in := `FakeSource { plugin_output = "fake" }`
	out := rewritePluginIOKeysForLegacy(in, true)
	if !strings.Contains(out, "result_table_name") || strings.Contains(out, "plugin_output") {
		t.Fatalf("rewrite failed: %s", out)
	}
}

func TestCuratedSeedCredentialVarsAndCoverage(t *testing.T) {
	items, err := loadCuratedSeedTemplates()
	if err != nil {
		t.Fatalf("load seeds: %v", err)
	}
	requiredIDs := []string{
		"transform-copy-field",
		"sink-hive-basic",
		"sink-hive-kerberos",
		"sink-hive-s3",
		"source-localfile-json",
		"source-s3file-json",
		"source-hdfsfile-json",
		"source-ftpfile-json",
	}
	byID := map[string]curatedSeedTemplate{}
	for _, item := range items {
		byID[item.ID] = item
	}
	for _, id := range requiredIDs {
		if _, ok := byID[id]; !ok {
			t.Fatalf("missing required seed %s", id)
		}
	}

	expectedVars := []string{
		"jdbc_password",
		"cdc_password",
		"ftp_password",
		"s3_access_key",
		"s3_secret_key",
	}
	joined := strings.Builder{}
	for _, item := range items {
		joined.WriteString(item.Content)
		joined.WriteByte('\n')
	}
	all := joined.String()
	for _, name := range expectedVars {
		needle := "{{" + name + "}}"
		if !strings.Contains(all, needle) {
			t.Fatalf("credential var %s not found in curated seeds", needle)
		}
	}
}

func TestCreateCuratedComboKeepsFourSections(t *testing.T) {
	service := newCuratedTestService(t)
	ctx := context.Background()
	content := `
env {
  job.mode = "BATCH"
}

source {
  Jdbc {
    plugin_output = "src"
    password = "{{jdbc_password}}"
  }
}

transform {
  Copy {
    plugin_input = "src"
    plugin_output = "staged"
  }
}

sink {
  Hive {
    plugin_input = ["staged"]
  }
}
`
	parsed, err := service.ParseCuratedCombo(ctx, &ParseCuratedComboRequest{Content: content})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Present) != 4 {
		t.Fatalf("present=%v", parsed.Present)
	}
	created, err := service.CreateCuratedTemplate(ctx, &CreateCuratedTemplateRequest{
		Name:    "combo-with-transform",
		Section: CuratedSectionCombo,
		Content: parsed.Combined,
	}, 1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Section != CuratedSectionCombo {
		t.Fatalf("section=%s", created.Section)
	}
	for _, part := range []string{"env", "source", "transform", "sink", "{{jdbc_password}}"} {
		if !strings.Contains(created.Content, part) {
			t.Fatalf("combo content missing %q: %s", part, created.Content)
		}
	}
}

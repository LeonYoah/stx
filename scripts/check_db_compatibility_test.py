#!/usr/bin/env python3
# -*- coding: utf-8 -*-
# Licensed to the Apache Software Foundation (ASF) under one or more
# contributor license agreements.  See the NOTICE file distributed with
# this work for additional information regarding copyright ownership.
# The ASF licenses this file to You under the Apache License, Version 2.0
# (the "License"); you may not use this file except in compliance with
# the License.  You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import check_db_compatibility as checker


MODEL_FIXTURE = """package cluster

type Cluster struct {
	ID     uint                   `gorm:"primaryKey"`
	Config map[string]interface{} `gorm:"type:json"`
}

func (Cluster) TableName() string {
	return "clusters"
}

type JsonbItem struct {
	ID   uint   `gorm:"primaryKey"`
	Data string `gorm:"type:jsonb"`
}

func (JsonbItem) TableName() string {
	return "jsonb_items"
}

type PlainHost struct {
	ID   uint   `gorm:"primaryKey"`
	Name string `gorm:"size:100"`
}

func (PlainHost) TableName() string {
	return "hosts"
}
"""


class DistinctJsonCompatibilityTest(unittest.TestCase):
    def scan_fixture(self, repo_code: str):
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "model.go"), "w", encoding="utf-8") as f:
                f.write(MODEL_FIXTURE)
            with open(os.path.join(tmp, "repository.go"), "w", encoding="utf-8") as f:
                f.write(repo_code)
            return checker.check_distinct_on_json_columns(tmp)

    def test_blocks_distinct_star_on_json_table(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Distinct("clusters.*").Find(nil) }\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_TABLE", violations[0])

    def test_blocks_multiline_chained_distinct_star(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) {\n'
            '  db.WithContext(nil).\n'
            '    Distinct("clusters.*").\n'
            '    Find(nil)\n'
            '}\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_TABLE", violations[0])

    def test_blocks_unqualified_distinct_star(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Distinct("*").Find(nil) }\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_TABLE", violations[0])

    def test_blocks_select_star_chained_with_distinct(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Select("clusters.*").Joins("JOIN x").Distinct().Find(nil) }\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_TABLE", violations[0])

    def test_blocks_distinct_chained_with_select_star(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Distinct().Select("clusters.*").Find(nil) }\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_TABLE", violations[0])

    def test_blocks_distinct_on_json_column(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Distinct("clusters.id", "clusters.config").Find(nil) }\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_COLUMN", violations[0])

    def test_blocks_raw_sql_select_distinct_on_json_table(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Raw("SELECT DISTINCT clusters.* FROM clusters") }\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_TABLE", violations[0])

    def test_blocks_raw_sql_select_distinct_json_column_list(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Raw("SELECT DISTINCT clusters.id, clusters.config FROM clusters") }\n'
        )
        self.assertEqual(len(violations), 1)
        self.assertIn("FORBIDDEN_DISTINCT_ON_JSON_COLUMN", violations[0])

    def test_allows_distinct_scalar_column_on_json_table(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) { db.Distinct("clusters.id").Find(nil) }\n'
        )
        self.assertEqual(violations, [])

    def test_allows_distinct_star_on_jsonb_and_plain_tables(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) {\n'
            '  db.Distinct("jsonb_items.*").Find(nil)\n'
            '  db.Distinct("hosts.*").Find(nil)\n'
            '}\n'
        )
        self.assertEqual(violations, [])

    def test_allows_distinct_pluck_and_separate_statements(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) {\n'
            '  db.Select("clusters.*").Find(nil)\n'
            '  db.Distinct().Pluck("id", nil)\n'
            '}\n'
        )
        self.assertEqual(violations, [])

    def test_allows_where_exists_without_distinct(self):
        violations = self.scan_fixture(
            'package cluster\nfunc q(db any) {\n'
            '  db.Where("EXISTS (SELECT 1 FROM cluster_nodes WHERE cluster_nodes.cluster_id = clusters.id)").Find(nil)\n'
            '}\n'
        )
        self.assertEqual(violations, [])

    def test_collects_custom_column_tag_and_ignores_jsonb(self):
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "model.go"), "w", encoding="utf-8") as f:
                f.write(
                    'package demo\n'
                    'type CustomModel struct {\n'
                    '  Raw map[string]interface{} `gorm:"column:raw_payload;type:json"`\n'
                    '  Bin string `gorm:"column:bin_payload;type:jsonb"`\n'
                    '}\n'
                    'func (c *CustomModel) TableName() string { return "custom_models" }\n'
                )
            tables = checker.collect_json_tables(tmp)
            self.assertEqual(tables, {"custom_models": {"raw_payload"}})

    def test_scan_file_preserves_line_numbers_after_comments(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "repo.go")
            with open(path, "w", encoding="utf-8") as f:
                f.write(
                    "/*\n"
                    " * Licensed header line 1\n"
                    " * Licensed header line 2\n"
                    " */\n"
                    "package demo\n"
                    "func q(db any) {\n"
                    '  db.Order("created_at DESC").\n'
                    "    First(nil)\n"
                    "}\n"
                )
            violations = checker.scan_file(path)
            self.assertEqual(len(violations), 1)
            self.assertIn("FORBIDDEN_ORDER_DESC_FIRST", violations[0])
            self.assertIn("repo.go:7", violations[0])


if __name__ == "__main__":
    unittest.main()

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

import "testing"

func TestExtractWebUIDAGNodes_LegacyDetailMode(t *testing.T) {
	vertices := map[string]ConfigToolWebUIDAGVertexInfo{
		"1": {
			VertexID:      1,
			Type:          "source",
			ConnectorType: "Source[0]-Jdbc",
			TablePaths:    []string{"db.orders"},
			TableColumns: map[string][]string{
				"db.orders": {"id", "amount"},
			},
			TableSchemas: map[string]map[string]interface{}{
				"db.orders": {"schema": true},
			},
			SaveModePreviews: map[string]ConfigToolSinkSaveModePreviewTable{},
			SaveModeWarnings: []string{"warning"},
		},
	}

	full := extractWebUIDAGNodes(vertices, true)
	if len(full) != 1 {
		t.Fatalf("expected one node, got %d", len(full))
	}
	if _, ok := full[0]["tableSchemas"]; !ok {
		t.Fatal("expected full legacy node to keep tableSchemas")
	}
	if _, ok := full[0]["saveModeWarnings"]; !ok {
		t.Fatal("expected full legacy node to keep saveModeWarnings")
	}

	lightweight := extractWebUIDAGNodes(vertices, false)
	if len(lightweight) != 1 {
		t.Fatalf("expected one node, got %d", len(lightweight))
	}
	if _, ok := lightweight[0]["tableSchemas"]; ok {
		t.Fatal("expected lightweight legacy node to omit tableSchemas")
	}
	if _, ok := lightweight[0]["saveModePreviews"]; ok {
		t.Fatal("expected lightweight legacy node to omit saveModePreviews")
	}
	if got := lightweight[0]["name"]; got != "Source[0]-Jdbc" {
		t.Fatalf("expected connector name to remain, got %v", got)
	}
}

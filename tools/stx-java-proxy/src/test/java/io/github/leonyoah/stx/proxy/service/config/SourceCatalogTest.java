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

package io.github.leonyoah.stx.proxy.service.config;

import org.apache.seatunnel.shade.com.typesafe.config.ConfigFactory;

import org.apache.seatunnel.api.table.catalog.CatalogTable;
import org.apache.seatunnel.api.table.catalog.CatalogTableUtil;
import org.apache.seatunnel.api.table.type.BasicType;
import org.apache.seatunnel.api.table.type.SeaTunnelDataType;
import org.apache.seatunnel.api.table.type.SeaTunnelRowType;

import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;

class SourceCatalogTest {
    @Test
    void selectedAndLogicalRemainIndependent() {
        SeaTunnelRowType row =
                new SeaTunnelRowType(
                        new String[] {"id"}, new SeaTunnelDataType[] {BasicType.INT_TYPE});
        CatalogTable logical =
                CatalogTableUtil.getCatalogTable("schema", "default", "default", "default", row);
        List<CatalogTable> selected = new ArrayList<>();
        for (int i = 0; i < 8; i++)
            selected.add(CatalogTableUtil.getCatalogTable("db", "app", "sales", "t" + i, row));
        SourceCatalog first =
                new SourceCatalog(Collections.singletonList(logical), selected.subList(0, 5));
        SourceCatalog second =
                new SourceCatalog(Collections.singletonList(logical), selected.subList(4, 8));
        for (String selection :
                Arrays.asList(
                        "table-pattern=\"app.sales.t.*\"",
                        "table-names=[t0,t1,t2,t3,t4,t5,t6,t7]")) {
            Map<String, Object> result =
                    SourceCatalog.metadata(
                            1,
                            "MySQL-CDC",
                            ConfigFactory.parseString(selection + "\npassword=hidden"),
                            Arrays.asList(first, second));
            assertEquals(8, result.get("totalCount"));
            assertEquals(8, ((List<?>) result.get("objects")).size());
            assertEquals(
                    "default.default.default", first.output.get(0).getTablePath().getFullName());
            assertFalse(result.toString().contains("hidden"));
            assertFalse(result.toString().contains("defaultValue"));
        }
    }

    @Test
    void unsupportedSourceOnlyReturnsSelectionRules() {
        SourceCatalog unsupported = SourceCatalog.from(new Object(), Collections.emptyList());
        Map<String, Object> result =
                SourceCatalog.metadata(
                        0,
                        "Other",
                        ConfigFactory.parseString("table-pattern=\"db.users.*\""),
                        Collections.singletonList(unsupported));
        assertNull(result.get("totalCount"));
        assertEquals("unsupported", result.get("reason"));
        assertEquals("db.users.*", ((Map<?, ?>) result.get("configured")).get("table-pattern"));
    }
}

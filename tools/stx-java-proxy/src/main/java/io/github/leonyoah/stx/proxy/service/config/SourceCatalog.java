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

import org.apache.seatunnel.shade.com.typesafe.config.Config;

import org.apache.seatunnel.api.table.catalog.CatalogTable;
import org.apache.seatunnel.api.table.catalog.Column;
import org.apache.seatunnel.api.table.catalog.PrimaryKey;
import org.apache.seatunnel.api.table.catalog.TablePath;
import org.apache.seatunnel.api.table.type.DecimalType;

import io.github.leonyoah.stx.proxy.service.support.SourceMetadata;

import java.lang.reflect.Field;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Map;

import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.fields;
import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.missing;
import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.schema;
import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.text;

final class SourceCatalog {
    private static final String PREFIX = "org.apache.seatunnel.connectors.seatunnel.";
    private static final String CDC =
            "org.apache.seatunnel.connectors.cdc.base.source.IncrementalSource";
    private static final List<String> CDC_CLASSES =
            Arrays.asList(
                    "cdc.mysql.source.MySqlIncrementalSource",
                    "cdc.oracle.source.OracleIncrementalSource",
                    "cdc.postgres.source.PostgresIncrementalSource",
                    "cdc.sqlserver.source.SqlServerIncrementalSource",
                    "cdc.db2.source.Db2IncrementalSource",
                    "cdc.mongodb.MongodbIncrementalSource",
                    "cdc.opengauss.OpengaussIncrementalSource");
    final List<CatalogTable> output;
    private final List<CatalogTable> selected;

    static SourceCatalog from(Object source, List<CatalogTable> output) {
        return new SourceCatalog(output, resolve(source, output));
    }

    SourceCatalog(List<CatalogTable> output, List<CatalogTable> selected) {
        this.output = output;
        this.selected = selected;
    }

    private static List<CatalogTable> resolve(Object source, List<CatalogTable> output) {
        if (source == null) return null;
        String type = source.getClass().getName();
        if (!type.startsWith(PREFIX)) return null;
        String connector = type.substring(PREFIX.length());
        if (Arrays.asList(
                        "jdbc.source.JdbcSource",
                        "iceberg.source.IcebergSource",
                        "paimon.source.PaimonSource")
                .contains(connector)) return output;
        if (!CDC_CLASSES.contains(connector)) return null;
        try {
            Class<?> base = Class.forName(CDC, false, source.getClass().getClassLoader());
            if (!base.isInstance(source)) return null;
            Field field = base.getDeclaredField("catalogTables");
            if (field.getType() != List.class) return null;
            field.setAccessible(true);
            List<CatalogTable> tables = new ArrayList<>();
            for (Object value : (List<?>) field.get(source)) {
                if (!(value instanceof CatalogTable)) return null;
                tables.add((CatalogTable) value);
            }
            return tables;
        } catch (ReflectiveOperationException | RuntimeException | LinkageError ignored) {
            return null;
        }
    }

    static Map<String, Object> metadata(
            int index, String plugin, Config config, List<SourceCatalog> batches) {
        SourceMetadata selected = new SourceMetadata("selected");
        Map<String, Object> configured = fields("scope", "configured");
        boolean resolved = false;
        try {
            for (String key : Arrays.asList("table-pattern", "database-pattern")) {
                if (config.hasPath(key)) configured.put(key, text(config.getString(key)));
            }
            if (config.hasPath("table-names")) {
                List<String> names = new ArrayList<>();
                for (String name : config.getStringList("table-names")) {
                    if (names.size() == 1024) {
                        configured.put("truncated", true);
                        break;
                    }
                    if (text(name) != null) names.add(name);
                }
                configured.put("table-names", names);
            }
            boolean query =
                    config.hasPath("query")
                            || config.hasPath("table_list")
                                    && config.getConfigList("table_list").stream()
                                            .anyMatch(item -> item.hasPath("query"));
            boolean sharding =
                    config.hasPath("dag-parsing.mode")
                            && "SHARDING".equalsIgnoreCase(config.getString("dag-parsing.mode"));
            for (SourceCatalog batch : batches) {
                if (batch.selected == null || query && "Jdbc".equalsIgnoreCase(plugin)) {
                    selected.partial("unsupported");
                    continue;
                }
                if (sharding || batch.selected.isEmpty()) selected.partial("incomplete");
                for (CatalogTable table : batch.selected) {
                    TablePath path = table.getTablePath();
                    if (path == null || TablePath.DEFAULT.equals(path)) {
                        selected.partial("invalid_identity");
                        continue;
                    }
                    resolved = true;
                    Map<String, Object> schema;
                    try {
                        schema = columns(table, config);
                    } catch (RuntimeException | LinkageError ignored) {
                        schema = missing("missing_columns");
                    }
                    selected.add(
                            "table",
                            table.getCatalogName(),
                            path.getDatabaseName(),
                            path.getSchemaName(),
                            path.getTableName(),
                            path.getFullName(),
                            schema);
                }
            }
        } catch (RuntimeException | LinkageError ignored) {
            selected.partial("unsupported");
        }
        Map<String, Object> result =
                selected.result(index, plugin, resolved ? "catalog" : "configuration", resolved);
        result.put("configured", configured);
        return result;
    }

    private static Map<String, Object> columns(CatalogTable table, Config config) {
        List<Map<String, Object>> columns = new ArrayList<>();
        for (Column c : table.getTableSchema().getColumns()) {
            Object type = c.getDataType();
            if (columns.size() >= 4096) return missing("budget");
            columns.add(
                    fields(
                            "name",
                            text(c.getName()),
                            "position",
                            columns.size() + 1,
                            "nativeType",
                            text(c.getSourceType()),
                            "seaTunnelType",
                            type == null ? null : text(type.toString()),
                            "length",
                            c.getColumnLength(),
                            "precision",
                            type instanceof DecimalType
                                    ? ((DecimalType) type).getPrecision()
                                    : null,
                            "scale",
                            c.getScale(),
                            "nullable",
                            c.isNullable()));
        }
        PrimaryKey key = table.getTableSchema().getPrimaryKey();
        boolean override = false;
        if (key != null && config.hasPath("table-names-config")) {
            for (Config entry : config.getConfigList("table-names-config")) {
                if (entry.hasPath("table")
                        && entry.hasPath("primaryKeys")
                        && table.getTablePath().getFullName().equals(entry.getString("table"))
                        && key.getColumnNames().equals(entry.getStringList("primaryKeys")))
                    override = true;
            }
        }
        return schema(
                columns,
                key == null ? null : key.getColumnNames(),
                override ? "configuration" : "connector");
    }
}

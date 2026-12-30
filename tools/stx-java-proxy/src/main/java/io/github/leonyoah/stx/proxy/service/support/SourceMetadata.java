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

package io.github.leonyoah.stx.proxy.service.support;

import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collection;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Pattern;

public final class SourceMetadata {
    private static final Pattern UNSAFE =
            Pattern.compile(
                    "(?i)://|[\\p{Cntrl}]|(?:password|passwd|secret|token|access[_-]?key)\\s*[:=]|\\$\\{");
    private final Map<List<String>, Map<String, Object>> objects = new LinkedHashMap<>();
    private final List<Map<String, Object>> positions = new ArrayList<>();
    private final String scope;
    private String reason;
    private boolean truncated;
    private int columns;

    public SourceMetadata(String scope) {
        this.scope = scope;
    }

    public static String text(Object value) {
        if (!(value instanceof String)) return null;
        String s = (String) value;
        return s.isEmpty() || s.length() > 512 || UNSAFE.matcher(s).find() ? null : s;
    }

    public static Map<String, Object> fields(Object... pairs) {
        Map<String, Object> data = new LinkedHashMap<>();
        for (int i = 0; i < pairs.length; i += 2) data.put((String) pairs[i], pairs[i + 1]);
        return data;
    }

    public static Map<String, Object> missing(String reason) {
        return fields(
                "coverage",
                "unknown",
                "columns",
                Collections.emptyList(),
                "primaryKey",
                null,
                "reason",
                reason);
    }

    public static Map<String, Object> schema(
            List<Map<String, Object>> columns, Collection<?> keys, String keyOrigin) {
        if (columns.isEmpty()) return missing("missing_columns");
        boolean complete = true;
        int position = 0;
        for (Map<String, Object> column : columns) {
            if (column.get("name") == null
                    || !Integer.valueOf(++position).equals(column.get("position"))
                    || (column.get("nativeType") == null && column.get("seaTunnelType") == null))
                complete = false;
        }
        List<String> names = null;
        if (keys != null) {
            names = new ArrayList<>();
            for (Object key : keys) {
                String name = text(key);
                if (name == null
                        || columns.stream().noneMatch(column -> name.equals(column.get("name")))) {
                    names = null;
                    complete = false;
                    break;
                }
                names.add(name);
            }
        }
        return fields(
                "coverage",
                complete ? "complete" : "partial",
                "columns",
                columns,
                "primaryKey",
                names,
                "keyOrigin",
                keyOrigin,
                "reason",
                complete ? null : "missing_columns");
    }

    public void partial(String code) {
        if (reason == null) reason = code;
        if ("budget".equals(code)) {
            reason = code;
            truncated = true;
        }
    }

    public boolean empty() {
        return objects.isEmpty() && positions.isEmpty() && reason == null;
    }

    public void position(Map<String, Object> position) {
        if (positions.size() < 2048) positions.add(position);
        else partial("budget");
    }

    public void add(
            String kind,
            String catalog,
            String database,
            String schemaName,
            String name,
            String fullName,
            Map<String, Object> schema) {
        if (text(fullName) == null
                || text(name) == null
                || (catalog != null && !catalog.isEmpty() && text(catalog) == null)
                || (database != null && !database.isEmpty() && text(database) == null)
                || (schemaName != null && !schemaName.isEmpty() && text(schemaName) == null)) {
            partial("invalid_identity");
            return;
        }
        List<String> key = Arrays.asList(kind, catalog, database, schemaName, name);
        Map<String, Object> previous = objects.get(key);
        if (previous != null) {
            if (!previous.get("schema").equals(schema))
                previous.put("schema", missing("schema_conflict"));
            return;
        }
        if (objects.size() >= 1024) {
            partial("budget");
            return;
        }
        columns += ((Collection<?>) schema.get("columns")).size();
        if (columns > 4096) {
            schema = missing("budget");
            truncated = true;
        }
        objects.put(
                key,
                fields(
                        "kind",
                        kind,
                        "catalog",
                        catalog,
                        "database",
                        database,
                        "schemaName",
                        schemaName,
                        "name",
                        name,
                        "fullName",
                        fullName,
                        "schema",
                        schema));
    }

    public Map<String, Object> result(int index, String plugin, String origin, boolean complete) {
        boolean known = !objects.isEmpty();
        complete &= reason == null && known;
        return fields(
                "source",
                fields(
                        "configIndex",
                        index,
                        "plugin",
                        text(plugin),
                        "actionName",
                        text("Source[" + index + "]-" + plugin)),
                "origin",
                origin,
                "observedAt",
                Instant.now().toString(),
                "scope",
                scope,
                "coverage",
                complete ? "complete" : known ? "partial" : "unknown",
                "knownCount",
                objects.size(),
                "totalCount",
                complete ? objects.size() : null,
                "objects",
                new ArrayList<>(objects.values()),
                "positions",
                positions,
                "truncated",
                truncated,
                "reason",
                complete ? null : reason != null ? reason : known ? "incomplete" : "missing_state");
    }
}

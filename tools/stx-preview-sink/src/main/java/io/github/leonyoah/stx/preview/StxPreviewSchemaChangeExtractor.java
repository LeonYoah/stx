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

package io.github.leonyoah.stx.preview;

import org.apache.seatunnel.api.table.catalog.Column;
import org.apache.seatunnel.api.table.catalog.TableIdentifier;
import org.apache.seatunnel.api.table.schema.event.AlterTableAddColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableChangeColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableColumnsEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableDropColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableModifyColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableNameEvent;
import org.apache.seatunnel.api.table.schema.event.SchemaChangeEvent;

import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

final class StxPreviewSchemaChangeExtractor {

    private StxPreviewSchemaChangeExtractor() {}

    static Map<String, Object> extract(
            SchemaChangeEvent event,
            String fallbackTableId,
            int schemaVersion,
            List<String> beforeColumns,
            List<String> afterColumns) {
        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put("type", "schema_change");
        payload.put("table_id", resolveTableId(event, fallbackTableId));
        payload.put("schema_version", schemaVersion);
        boolean isRestore = isRestoreEvent(event);
        payload.put("event_type", resolveEventType(event, isRestore));
        payload.put("is_restore", isRestore);
        String statement = resolveStatement(event);
        if (statement != null && !statement.isEmpty()) {
            payload.put("statement", statement);
        }
        payload.put("before_columns", beforeColumns);
        payload.put("after_columns", afterColumns);
        payload.put("detail", extractDetail(event));
        return payload;
    }

    static String resolveTableId(SchemaChangeEvent event, String fallbackTableId) {
        if (event != null) {
            try {
                TableIdentifier identifier = event.tableIdentifier();
                if (identifier != null && identifier.toTablePath() != null) {
                    String tablePath = identifier.toTablePath().toString();
                    if (!tablePath.isEmpty()) {
                        return tablePath;
                    }
                }
            } catch (RuntimeException ignored) {
            }
        }
        return fallbackTableId == null ? "" : fallbackTableId;
    }

    static boolean isRestoreEvent(SchemaChangeEvent event) {
        if (event == null) {
            return false;
        }
        if ("RestoreTableSchemaEvent".equals(event.getClass().getSimpleName())) {
            return true;
        }
        String eventTypeName = readEventTypeName(event);
        return "SCHEMA_CHANGE_RESTORE".equals(eventTypeName);
    }

    static String resolveEventType(SchemaChangeEvent event, boolean isRestore) {
        if (event == null) {
            return "UNKNOWN";
        }
        if (isRestore) {
            return "RESTORE_SCHEMA";
        }
        if (event instanceof AlterTableAddColumnEvent) {
            return "ADD_COLUMN";
        }
        if (event instanceof AlterTableDropColumnEvent) {
            return "DROP_COLUMN";
        }
        if (event instanceof AlterTableModifyColumnEvent) {
            return "MODIFY_COLUMN";
        }
        if (event instanceof AlterTableChangeColumnEvent) {
            AlterTableChangeColumnEvent change = (AlterTableChangeColumnEvent) event;
            String oldCol = change.getOldColumn();
            Column newCol = change.getColumn();
            if (oldCol != null && newCol != null && !oldCol.equals(newCol.getName())) {
                return "RENAME_COLUMN";
            }
            return "CHANGE_COLUMN";
        }
        if (event instanceof AlterTableColumnsEvent) {
            return "ALTER_COLUMNS";
        }
        if (event instanceof AlterTableNameEvent) {
            return "RENAME_TABLE";
        }
        String simpleName = event.getClass().getSimpleName();
        if ("AlterTableCommentEvent".equals(simpleName)) {
            return "ALTER_TABLE_COMMENT";
        }
        if ("AlterColumnCommentEvent".equals(simpleName)) {
            return "ALTER_COLUMN_COMMENT";
        }
        String eventTypeName = readEventTypeName(event);
        if (eventTypeName != null && !eventTypeName.isEmpty()) {
            return normalizeEventTypeName(eventTypeName);
        }
        return simpleName;
    }

    private static String normalizeEventTypeName(String raw) {
        if (raw.startsWith("SCHEMA_CHANGE_")) {
            return raw.substring("SCHEMA_CHANGE_".length());
        }
        return raw;
    }

    private static String readEventTypeName(SchemaChangeEvent event) {
        try {
            Object eventType = event.getEventType();
            return eventType == null ? null : String.valueOf(eventType);
        } catch (Throwable ignored) {
            return null;
        }
    }

    static String resolveStatement(SchemaChangeEvent event) {
        if (event instanceof AlterTableEvent) {
            String stmt = ((AlterTableEvent) event).getStatement();
            if (stmt != null) {
                return stmt;
            }
        }
        Object raw = invokeOptionalGetter(event, "getStatement");
        return raw instanceof String ? (String) raw : null;
    }

    private static Map<String, Object> extractDetail(SchemaChangeEvent event) {
        Map<String, Object> detail = new LinkedHashMap<>();
        if (event == null) {
            return detail;
        }
        String dialect = invokeOptionalStringGetter(event, "getSourceDialectName");
        if (dialect != null && !dialect.isEmpty()) {
            detail.put("source_dialect", dialect);
        }
        if (event instanceof AlterTableAddColumnEvent) {
            AlterTableAddColumnEvent add = (AlterTableAddColumnEvent) event;
            putColumnDetail(detail, add.getColumn());
            detail.put("first", add.isFirst());
            if (add.getAfterColumn() != null) {
                detail.put("after_column", add.getAfterColumn());
            }
            return detail;
        }
        if (event instanceof AlterTableDropColumnEvent) {
            AlterTableDropColumnEvent drop = (AlterTableDropColumnEvent) event;
            detail.put("column", drop.getColumn());
            return detail;
        }
        if (event instanceof AlterTableModifyColumnEvent) {
            AlterTableModifyColumnEvent modify = (AlterTableModifyColumnEvent) event;
            putColumnDetail(detail, modify.getColumn());
            detail.put("first", modify.isFirst());
            if (modify.getAfterColumn() != null) {
                detail.put("after_column", modify.getAfterColumn());
            }
            return detail;
        }
        if (event instanceof AlterTableChangeColumnEvent) {
            AlterTableChangeColumnEvent change = (AlterTableChangeColumnEvent) event;
            detail.put("old_column", change.getOldColumn());
            putColumnDetail(detail, change.getColumn());
            detail.put("first", change.isFirst());
            if (change.getAfterColumn() != null) {
                detail.put("after_column", change.getAfterColumn());
            }
            return detail;
        }
        if (event instanceof AlterTableColumnsEvent) {
            AlterTableColumnsEvent composite = (AlterTableColumnsEvent) event;
            List<Map<String, Object>> subEvents = new ArrayList<>();
            if (composite.getEvents() != null) {
                for (AlterTableColumnEvent sub : composite.getEvents()) {
                    Map<String, Object> subEntry = new LinkedHashMap<>();
                    subEntry.put("event_type", resolveEventType(sub, false));
                    subEntry.putAll(extractDetail(sub));
                    subEvents.add(subEntry);
                }
            }
            detail.put("sub_events", subEvents);
            return detail;
        }
        if (event instanceof AlterTableNameEvent) {
            AlterTableNameEvent rename = (AlterTableNameEvent) event;
            if (rename.getNewTableIdentifier() != null
                    && rename.getNewTableIdentifier().toTablePath() != null) {
                detail.put("new_table", rename.getNewTableIdentifier().toTablePath().toString());
            }
            return detail;
        }
        String newComment = invokeOptionalStringGetter(event, "getNewComment");
        if (newComment != null) {
            detail.put("comment", newComment);
        }
        String columnName = invokeOptionalStringGetter(event, "getColumn");
        if (columnName != null) {
            detail.put("column", columnName);
        }
        return detail;
    }

    private static void putColumnDetail(Map<String, Object> detail, Column column) {
        if (column == null) {
            return;
        }
        detail.put("column", column.getName());
        if (column.getDataType() != null) {
            detail.put("data_type", String.valueOf(column.getDataType()));
        }
        detail.put("nullable", column.isNullable());
        if (column.getComment() != null) {
            detail.put("comment", column.getComment());
        }
    }

    private static String invokeOptionalStringGetter(Object target, String methodName) {
        Object result = invokeOptionalGetter(target, methodName);
        return result instanceof String ? (String) result : null;
    }

    private static Object invokeOptionalGetter(Object target, String methodName) {
        if (target == null) {
            return null;
        }
        try {
            Method method = target.getClass().getMethod(methodName);
            return method.invoke(target);
        } catch (Throwable ignored) {
            return null;
        }
    }
}

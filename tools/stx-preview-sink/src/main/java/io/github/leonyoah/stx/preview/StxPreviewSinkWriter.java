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

import org.apache.seatunnel.api.sink.SinkWriter;
import org.apache.seatunnel.api.sink.SupportMultiTableSinkWriter;
import org.apache.seatunnel.api.sink.SupportSchemaEvolutionSinkWriter;
import org.apache.seatunnel.api.table.catalog.CatalogTable;
import org.apache.seatunnel.api.table.schema.event.SchemaChangeEvent;
import org.apache.seatunnel.api.table.schema.handler.DataTypeChangeEventDispatcher;
import org.apache.seatunnel.api.table.schema.handler.DataTypeChangeEventHandler;
import org.apache.seatunnel.api.table.type.SeaTunnelDataType;
import org.apache.seatunnel.api.table.type.SeaTunnelRow;
import org.apache.seatunnel.api.table.type.SeaTunnelRowType;

import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

public class StxPreviewSinkWriter
        implements SinkWriter<SeaTunnelRow, Void, Void>,
                SupportMultiTableSinkWriter<Void>,
                SupportSchemaEvolutionSinkWriter {

    private final String fallbackTableId;
    private final StxPreviewHttpPoster poster;
    private final DataTypeChangeEventHandler dataTypeChangeEventHandler;
    private final int rowLimit;
    private final int batchSize;
    private final long flushIntervalMs;
    private final List<Map<String, Object>> pendingEvents;

    private SeaTunnelRowType rowType;
    private int schemaVersion = 1;
    private int sentRows = 0;
    private long lastFlushAtMs;

    public StxPreviewSinkWriter(
            CatalogTable catalogTable,
            String url,
            Map<String, String> headers,
            int rowLimit,
            int batchSize,
            long flushIntervalMs,
            int connectTimeoutMs,
            int readTimeoutMs) {
        this.rowType = catalogTable == null ? emptyRowType() : catalogTable.getSeaTunnelRowType();
        if (this.rowType == null) {
            this.rowType = emptyRowType();
        }
        this.fallbackTableId = resolveCatalogTableId(catalogTable);
        this.poster = new StxPreviewHttpPoster(url, headers, connectTimeoutMs, readTimeoutMs);
        this.dataTypeChangeEventHandler = new DataTypeChangeEventDispatcher();
        this.rowLimit = Math.max(0, rowLimit);
        this.batchSize = Math.max(1, batchSize);
        this.flushIntervalMs = Math.max(0L, flushIntervalMs);
        this.pendingEvents = new ArrayList<>(this.batchSize);
        this.lastFlushAtMs = System.currentTimeMillis();
    }

    @Override
    public void write(SeaTunnelRow element) throws IOException {
        if (element == null) {
            return;
        }
        if (rowLimit > 0 && sentRows >= rowLimit) {
            return;
        }
        String tableId = resolveRowTableId(element);
        String rowKind =
                element.getRowKind() == null ? "+I" : element.getRowKind().shortString();
        String[] fieldNames = rowType.getFieldNames();
        Object[] fields = element.getFields();
        int arity = fields == null ? 0 : fields.length;

        List<String> columns = new ArrayList<>(Math.max(fieldNames.length, arity));
        Map<String, Object> data = new LinkedHashMap<>();
        int shared = Math.min(fieldNames.length, arity);
        for (int i = 0; i < shared; i++) {
            String colName = fieldNames[i];
            columns.add(colName);
            data.put(colName, fields[i]);
        }
        boolean schemaMismatch = arity != fieldNames.length;
        for (int i = shared; i < fieldNames.length; i++) {
            columns.add(fieldNames[i]);
        }
        for (int i = shared; i < arity; i++) {
            String extraCol = "__extra_col_" + i;
            columns.add(extraCol);
            data.put(extraCol, fields[i]);
        }

        Map<String, Object> event = new LinkedHashMap<>();
        event.put("type", "row");
        event.put("table_id", tableId);
        event.put("row_kind", rowKind);
        event.put("schema_version", schemaVersion);
        event.put("columns", columns);
        event.put("data", data);
        if (schemaMismatch) {
            event.put("schema_mismatch", Boolean.TRUE);
        }

        pendingEvents.add(event);
        sentRows++;

        long now = System.currentTimeMillis();
        if (pendingEvents.size() >= batchSize
                || (flushIntervalMs > 0 && now - lastFlushAtMs >= flushIntervalMs)
                || (rowLimit > 0 && sentRows >= rowLimit)) {
            flush();
        }
    }

    @Override
    public void applySchemaChange(SchemaChangeEvent event) throws IOException {
        if (event == null) {
            return;
        }
        flush();

        List<String> beforeColumns = Arrays.asList(rowType.getFieldNames());
        SeaTunnelRowType updated = resolveUpdatedRowType(event);
        if (updated != null) {
            this.rowType = updated;
        }
        List<String> afterColumns = Arrays.asList(this.rowType.getFieldNames());
        this.schemaVersion++;

        Map<String, Object> schemaEvent =
                StxPreviewSchemaChangeExtractor.extract(
                        event, fallbackTableId, schemaVersion, beforeColumns, afterColumns);
        postEvents(Collections.singletonList(schemaEvent));
    }

    @Override
    public Optional<Void> prepareCommit() throws IOException {
        flush();
        return Optional.empty();
    }

    @Override
    public void abortPrepare() {}

    @Override
    public void close() throws IOException {
        flush();
    }

    public SeaTunnelRowType getCurrentRowType() {
        return rowType;
    }

    public int getSchemaVersion() {
        return schemaVersion;
    }

    private void flush() throws IOException {
        if (pendingEvents.isEmpty()) {
            return;
        }
        List<Map<String, Object>> batch = new ArrayList<>(pendingEvents);
        pendingEvents.clear();
        postEvents(batch);
        lastFlushAtMs = System.currentTimeMillis();
    }

    private void postEvents(List<Map<String, Object>> events) throws IOException {
        Map<String, Object> envelope = new LinkedHashMap<>();
        envelope.put("events", events);
        poster.postJson(StxPreviewJsonWriter.toJson(envelope));
    }

    private SeaTunnelRowType resolveUpdatedRowType(SchemaChangeEvent event) {
        CatalogTable changeAfter = event.getChangeAfter();
        if (changeAfter != null && changeAfter.getSeaTunnelRowType() != null) {
            return changeAfter.getSeaTunnelRowType();
        }
        try {
            SeaTunnelRowType applied = dataTypeChangeEventHandler.reset(rowType).apply(event);
            if (applied != null) {
                return applied;
            }
        } catch (RuntimeException ignored) {
        }
        return rowType;
    }

    private String resolveRowTableId(SeaTunnelRow element) {
        String tableId = element.getTableId();
        if (tableId != null && !tableId.trim().isEmpty()) {
            return tableId.trim();
        }
        return fallbackTableId;
    }

    private static String resolveCatalogTableId(CatalogTable catalogTable) {
        if (catalogTable == null || catalogTable.getTablePath() == null) {
            return "";
        }
        return catalogTable.getTablePath().toString();
    }

    private static SeaTunnelRowType emptyRowType() {
        return new SeaTunnelRowType(new String[0], new SeaTunnelDataType<?>[0]);
    }
}

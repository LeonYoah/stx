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

import org.apache.seatunnel.api.configuration.ReadonlyConfig;
import org.apache.seatunnel.api.sink.SeaTunnelSink;
import org.apache.seatunnel.api.sink.SinkWriter;
import org.apache.seatunnel.api.sink.SupportMultiTableSink;
import org.apache.seatunnel.api.sink.SupportSchemaEvolutionSink;
import org.apache.seatunnel.api.table.catalog.CatalogTable;
import org.apache.seatunnel.api.table.schema.SchemaChangeType;
import org.apache.seatunnel.api.table.type.SeaTunnelRow;

import java.io.IOException;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

public class StxPreviewSink
        implements SeaTunnelSink<SeaTunnelRow, Void, Void, Void>,
                SupportMultiTableSink,
                SupportSchemaEvolutionSink {

    private static final long serialVersionUID = 1L;

    private final CatalogTable catalogTable;
    private final String url;
    private final LinkedHashMap<String, String> headers;
    private final int rowLimit;
    private final int batchSize;
    private final long flushIntervalMs;
    private final int connectTimeoutMs;
    private final int readTimeoutMs;

    public StxPreviewSink(ReadonlyConfig config, CatalogTable catalogTable) {
        this.catalogTable = catalogTable;
        this.url = config.get(StxPreviewOptions.URL);
        Map<String, String> configuredHeaders = config.get(StxPreviewOptions.HEADERS);
        this.headers =
                configuredHeaders == null
                        ? new LinkedHashMap<String, String>()
                        : new LinkedHashMap<>(configuredHeaders);
        Integer configuredRowLimit = config.get(StxPreviewOptions.ROW_LIMIT);
        this.rowLimit =
                configuredRowLimit == null ? 100 : Math.max(0, configuredRowLimit.intValue());
        Integer configuredBatchSize = config.get(StxPreviewOptions.BATCH_SIZE);
        this.batchSize =
                configuredBatchSize == null ? 20 : Math.max(1, configuredBatchSize.intValue());
        Long configuredFlushInterval = config.get(StxPreviewOptions.FLUSH_INTERVAL_MS);
        this.flushIntervalMs =
                configuredFlushInterval == null
                        ? 500L
                        : Math.max(0L, configuredFlushInterval.longValue());
        Integer configuredConnectTimeout = config.get(StxPreviewOptions.CONNECT_TIMEOUT_MS);
        this.connectTimeoutMs =
                configuredConnectTimeout == null
                        ? 10000
                        : Math.max(1000, configuredConnectTimeout.intValue());
        Integer configuredReadTimeout = config.get(StxPreviewOptions.READ_TIMEOUT_MS);
        this.readTimeoutMs =
                configuredReadTimeout == null
                        ? 15000
                        : Math.max(1000, configuredReadTimeout.intValue());
    }

    @Override
    public String getPluginName() {
        return StxPreviewOptions.PLUGIN_NAME;
    }

    @Override
    public SinkWriter<SeaTunnelRow, Void, Void> createWriter(SinkWriter.Context context)
            throws IOException {
        return new StxPreviewSinkWriter(
                catalogTable,
                url,
                headers,
                rowLimit,
                batchSize,
                flushIntervalMs,
                connectTimeoutMs,
                readTimeoutMs);
    }

    @Override
    public Optional<CatalogTable> getWriteCatalogTable() {
        return Optional.ofNullable(catalogTable);
    }

    @Override
    public List<SchemaChangeType> supports() {
        return Arrays.asList(SchemaChangeType.values());
    }
}

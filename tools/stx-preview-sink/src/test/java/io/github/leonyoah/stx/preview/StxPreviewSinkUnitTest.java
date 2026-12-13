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
import org.apache.seatunnel.api.sink.SinkWriter;
import org.apache.seatunnel.api.sink.SupportMultiTableSink;
import org.apache.seatunnel.api.sink.SupportSchemaEvolutionSink;
import org.apache.seatunnel.api.sink.SupportSchemaEvolutionSinkWriter;
import org.apache.seatunnel.api.table.catalog.CatalogTable;
import org.apache.seatunnel.api.table.catalog.Column;
import org.apache.seatunnel.api.table.catalog.PhysicalColumn;
import org.apache.seatunnel.api.table.catalog.TableIdentifier;
import org.apache.seatunnel.api.table.catalog.TablePath;
import org.apache.seatunnel.api.table.catalog.TableSchema;
import org.apache.seatunnel.api.table.factory.Factory;
import org.apache.seatunnel.api.table.factory.TableSinkFactory;
import org.apache.seatunnel.api.table.factory.TableSinkFactoryContext;
import org.apache.seatunnel.api.table.schema.SchemaChangeType;
import org.apache.seatunnel.api.table.schema.event.AlterTableAddColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableChangeColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableColumnsEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableDropColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableModifyColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableNameEvent;
import org.apache.seatunnel.api.table.type.BasicType;
import org.apache.seatunnel.api.table.type.RowKind;
import org.apache.seatunnel.api.table.type.SeaTunnelRow;

import com.sun.net.httpserver.HttpServer;

import org.junit.jupiter.api.Assertions;
import org.junit.jupiter.api.Test;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.ObjectInputStream;
import java.io.ObjectOutputStream;
import java.math.BigDecimal;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.LocalDateTime;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.ServiceLoader;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

class StxPreviewSinkUnitTest {

    @Test
    void testFactorySpiDiscoveryAndOptionRule() {
        StxPreviewSinkFactory discovered = null;
        for (Factory factory : ServiceLoader.load(Factory.class)) {
            if ("StxPreview".equals(factory.factoryIdentifier())) {
                discovered = (StxPreviewSinkFactory) factory;
                break;
            }
        }
        Assertions.assertNotNull(discovered);
        Assertions.assertTrue(discovered instanceof TableSinkFactory);
        Assertions.assertFalse(discovered.optionRule().getRequiredOptions().isEmpty());
    }

    @Test
    void testJsonWriterHandlesEdgeTypes() {
        Map<String, Object> row = new LinkedHashMap<>();
        row.put("decimal", new BigDecimal("12345678901234567890.00123400"));
        row.put("nan", Double.NaN);
        row.put("inf", Float.POSITIVE_INFINITY);
        row.put("bytes", "abc".getBytes(StandardCharsets.UTF_8));
        row.put("time", LocalDateTime.of(2026, 12, 11, 10, 20, 30));
        row.put("escaped", "line1\n\"quoted\"\\tail");
        row.put("nil", null);

        String json = StxPreviewJsonWriter.toJson(row);
        Assertions.assertTrue(json.contains("\"decimal\":12345678901234567890.00123400"));
        Assertions.assertTrue(json.contains("\"nan\":null"));
        Assertions.assertTrue(json.contains("\"inf\":null"));
        Assertions.assertTrue(json.contains("\"bytes\":\"YWJj\""));
        Assertions.assertTrue(json.contains("\"time\":\"2026-12-11T10:20:30\""));
        Assertions.assertTrue(json.contains("\"escaped\":\"line1\\n\\\"quoted\\\"\\\\tail\""));
        Assertions.assertTrue(json.contains("\"nil\":null"));
    }

    @Test
    void testSinkSerializationAndCapabilities() throws Exception {
        CatalogTable table = sampleCatalogTable();
        Map<String, Object> rawConfig = new LinkedHashMap<>();
        rawConfig.put("url", "http://127.0.0.1:17800/api/v1/sync/preview/collect");
        rawConfig.put("headers", Collections.singletonMap("X-Preview-Token", "tok-1"));
        rawConfig.put("row_limit", 50);

        StxPreviewSinkFactory factory = new StxPreviewSinkFactory();
        StxPreviewSink sink =
                (StxPreviewSink)
                        factory.createSink(
                                        new TableSinkFactoryContext(
                                                table,
                                                ReadonlyConfig.fromMap(rawConfig),
                                                getClass().getClassLoader()))
                                .createSink();

        Assertions.assertTrue(sink instanceof SupportMultiTableSink);
        Assertions.assertTrue(sink instanceof SupportSchemaEvolutionSink);
        Assertions.assertEquals(Arrays.asList(SchemaChangeType.values()), sink.supports());

        ByteArrayOutputStream baos = new ByteArrayOutputStream();
        try (ObjectOutputStream oos = new ObjectOutputStream(baos)) {
            oos.writeObject(sink);
        }
        try (ObjectInputStream ois =
                new ObjectInputStream(new ByteArrayInputStream(baos.toByteArray()))) {
            StxPreviewSink restored = (StxPreviewSink) ois.readObject();
            Assertions.assertEquals("StxPreview", restored.getPluginName());
            Assertions.assertTrue(restored.getWriteCatalogTable().isPresent());
        }
    }

    @Test
    void testWriteRowKindsSchemaEvolutionAndRowLimit() throws Exception {
        final List<String> bodies = Collections.synchronizedList(new ArrayList<String>());
        final List<String> tokens = Collections.synchronizedList(new ArrayList<String>());

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/collect",
                exchange -> {
                    byte[] raw;
                    try (InputStream in = exchange.getRequestBody()) {
                        ByteArrayOutputStream out = new ByteArrayOutputStream();
                        byte[] buf = new byte[1024];
                        int n;
                        while ((n = in.read(buf)) != -1) {
                            out.write(buf, 0, n);
                        }
                        raw = out.toByteArray();
                    }
                    bodies.add(new String(raw, StandardCharsets.UTF_8));
                    tokens.add(exchange.getRequestHeaders().getFirst("X-Preview-Token"));
                    byte[] ok = "{\"data\":{\"collected\":true}}".getBytes(StandardCharsets.UTF_8);
                    exchange.sendResponseHeaders(200, ok.length);
                    exchange.getResponseBody().write(ok);
                    exchange.close();
                });
        server.start();
        try {
            String url = "http://127.0.0.1:" + server.getAddress().getPort() + "/collect";
            Map<String, Object> rawConfig = new LinkedHashMap<>();
            rawConfig.put("url", url);
            rawConfig.put("headers", Collections.singletonMap("X-Preview-Token", "secret-token"));
            rawConfig.put("row_limit", 4);
            rawConfig.put("batch_size", 2);
            rawConfig.put("flush_interval_ms", 60000L);

            CatalogTable table = sampleCatalogTable();
            StxPreviewSink sink = new StxPreviewSink(ReadonlyConfig.fromMap(rawConfig), table);
            SinkWriter<SeaTunnelRow, Void, Void> writer = sink.createWriter(null);
            Assertions.assertTrue(writer instanceof SupportSchemaEvolutionSinkWriter);
            StxPreviewSinkWriter previewWriter = (StxPreviewSinkWriter) writer;

            SeaTunnelRow r1 = new SeaTunnelRow(new Object[] {1L, "alice"});
            r1.setTableId("shop.users");
            r1.setRowKind(RowKind.INSERT);
            previewWriter.write(r1);

            SeaTunnelRow r2 = new SeaTunnelRow(new Object[] {1L, "alice_v2"});
            r2.setTableId("shop.users");
            r2.setRowKind(RowKind.UPDATE_AFTER);
            previewWriter.write(r2);

            Assertions.assertEquals(1, bodies.size());
            Assertions.assertEquals("secret-token", tokens.get(0));
            Assertions.assertTrue(bodies.get(0).contains("\"row_kind\":\"+I\""));
            Assertions.assertTrue(bodies.get(0).contains("\"row_kind\":\"+U\""));

            TableIdentifier tableId = table.getTableId();
            PhysicalColumn emailCol =
                    PhysicalColumn.of("email", BasicType.STRING_TYPE, 128L, true, null, null);
            AlterTableAddColumnEvent addEvent =
                    AlterTableAddColumnEvent.add(tableId, emailCol);
            addEvent.setStatement("ALTER TABLE shop.users ADD COLUMN email VARCHAR(128)");
            previewWriter.applySchemaChange(addEvent);

            Assertions.assertEquals(2, previewWriter.getSchemaVersion());
            Assertions.assertEquals(
                    Arrays.asList("id", "name", "email"),
                    Arrays.asList(previewWriter.getCurrentRowType().getFieldNames()));
            Assertions.assertEquals(2, bodies.size());
            Assertions.assertTrue(bodies.get(1).contains("\"type\":\"schema_change\""));
            Assertions.assertTrue(bodies.get(1).contains("\"event_type\":\"ADD_COLUMN\""));
            Assertions.assertTrue(bodies.get(1).contains("\"after_columns\":[\"id\",\"name\",\"email\"]"));

            SeaTunnelRow r3 = new SeaTunnelRow(new Object[] {2L, "bob", "bob@example.com"});
            r3.setTableId("shop.users");
            r3.setRowKind(RowKind.DELETE);
            previewWriter.write(r3);

            PhysicalColumn fullNameCol =
                    PhysicalColumn.of("full_name", BasicType.STRING_TYPE, 255L, true, null, null);
            AlterTableColumnsEvent batchEvent =
                    new AlterTableColumnsEvent(
                            tableId,
                            Arrays.asList(
                                    AlterTableChangeColumnEvent.change(
                                            tableId, "name", fullNameCol),
                                    AlterTableModifyColumnEvent.modify(
                                            tableId,
                                            PhysicalColumn.of(
                                                    "email",
                                                    BasicType.STRING_TYPE,
                                                    512L,
                                                    true,
                                                    null,
                                                    null)),
                                    new AlterTableDropColumnEvent(tableId, "email")));
            batchEvent.setStatement("ALTER TABLE shop.users CHANGE name full_name, DROP COLUMN email");
            previewWriter.applySchemaChange(batchEvent);

            Assertions.assertEquals(3, previewWriter.getSchemaVersion());
            Assertions.assertEquals(
                    Arrays.asList("id", "full_name"),
                    Arrays.asList(previewWriter.getCurrentRowType().getFieldNames()));

            SeaTunnelRow r4 = new SeaTunnelRow(new Object[] {3L, "charlie"});
            r4.setTableId("shop.users");
            r4.setRowKind(RowKind.INSERT);
            previewWriter.write(r4);

            SeaTunnelRow r5DroppedByLimit = new SeaTunnelRow(new Object[] {4L, "dave"});
            r5DroppedByLimit.setTableId("shop.users");
            previewWriter.write(r5DroppedByLimit);
            previewWriter.close();

            String joined = String.join("\n", bodies);
            Assertions.assertTrue(joined.contains("\"bob@example.com\""));
            Assertions.assertTrue(joined.contains("\"row_kind\":\"-D\""));
            Assertions.assertTrue(joined.contains("\"full_name\":\"charlie\""));
            Assertions.assertFalse(joined.contains("dave"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void testQuietPeriodPeriodicFlushAndRenameFallback() throws Exception {
        List<String> bodies = Collections.synchronizedList(new ArrayList<>());
        CountDownLatch flushLatch = new CountDownLatch(1);
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/collect",
                exchange -> {
                    byte[] raw;
                    try (InputStream in = exchange.getRequestBody()) {
                        ByteArrayOutputStream out = new ByteArrayOutputStream();
                        byte[] buf = new byte[256];
                        int n;
                        while ((n = in.read(buf)) != -1) {
                            out.write(buf, 0, n);
                        }
                        raw = out.toByteArray();
                    }
                    bodies.add(new String(raw, StandardCharsets.UTF_8));
                    flushLatch.countDown();
                    byte[] ok = "{\"error_msg\":\"\"}".getBytes(StandardCharsets.UTF_8);
                    exchange.sendResponseHeaders(200, ok.length);
                    exchange.getResponseBody().write(ok);
                    exchange.close();
                });
        server.start();
        StxPreviewSinkWriter previewWriter = null;
        try {
            String url = "http://127.0.0.1:" + server.getAddress().getPort() + "/collect";
            CatalogTable table = sampleCatalogTable();
            previewWriter =
                    new StxPreviewSinkWriter(
                            table, url, Collections.emptyMap(), 20, 10, 100L, 3000, 3000);

            SeaTunnelRow row = new SeaTunnelRow(new Object[] {1L, "quiet"});
            row.setRowKind(RowKind.INSERT);
            previewWriter.write(row);

            Assertions.assertTrue(
                    flushLatch.await(3, TimeUnit.SECONDS),
                    "expected buffered row to flush during quiet period");
            Assertions.assertTrue(bodies.get(0).contains("\"quiet\""));

            TableIdentifier renamed =
                    TableIdentifier.of("default", TablePath.of("shop", "users_v2"));
            previewWriter.applySchemaChange(
                    new AlterTableNameEvent(table.getTableId(), renamed));

            SeaTunnelRow postRename = new SeaTunnelRow(new Object[] {2L, "after_rename"});
            previewWriter.write(postRename);
            previewWriter.close();

            String joined = String.join("\n", bodies);
            Assertions.assertTrue(joined.contains("\"new_table\":\"shop.users_v2\""));
            Assertions.assertTrue(joined.contains("\"table_id\":\"shop.users_v2\""));
        } finally {
            if (previewWriter != null) {
                previewWriter.close();
            }
            server.stop(0);
        }
    }

    @Test
    void testJsonWriterHandlesSqlDateTimeAndHttpPosterRejectsNonHttpScheme() {
        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put("sql_date", java.sql.Date.valueOf("2026-12-12"));
        payload.put("sql_time", java.sql.Time.valueOf("23:55:00"));
        payload.put("util_date", new java.util.Date(0L));
        String json = StxPreviewJsonWriter.toJson(payload);
        Assertions.assertTrue(json.contains("\"sql_date\":\"2026-12-12\""));
        Assertions.assertTrue(json.contains("\"sql_time\":\"23:55:00\""));
        Assertions.assertTrue(json.contains("\"util_date\":\"1970-01-01T00:00:00Z\""));

        StxPreviewHttpPoster badPoster =
                new StxPreviewHttpPoster("file:///tmp/evil", Collections.emptyMap(), 1000, 1000);
        Assertions.assertThrows(IOException.class, () -> badPoster.postJson("{}"));
    }

    private static CatalogTable sampleCatalogTable() {
        TableIdentifier identifier = TableIdentifier.of("default", TablePath.of("shop", "users"));
        TableSchema schema =
                TableSchema.builder()
                        .columns(
                                Arrays.<Column>asList(
                                        PhysicalColumn.of(
                                                "id",
                                                BasicType.LONG_TYPE,
                                                (Long) null,
                                                false,
                                                null,
                                                null),
                                        PhysicalColumn.of(
                                                "name",
                                                BasicType.STRING_TYPE,
                                                128L,
                                                true,
                                                null,
                                                null)))
                        .build();
        return CatalogTable.of(
                identifier,
                schema,
                Collections.<String, String>emptyMap(),
                Collections.<String>emptyList(),
                null);
    }
}

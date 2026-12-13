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

package io.github.leonyoah.stx.preview.compat;

import org.apache.seatunnel.api.configuration.ReadonlyConfig;
import org.apache.seatunnel.api.sink.SeaTunnelSink;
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
import org.apache.seatunnel.api.table.schema.event.AlterTableDropColumnEvent;
import org.apache.seatunnel.api.table.schema.event.AlterTableModifyColumnEvent;
import org.apache.seatunnel.api.table.schema.event.SchemaChangeEvent;
import org.apache.seatunnel.api.table.type.BasicType;
import org.apache.seatunnel.api.table.type.RowKind;
import org.apache.seatunnel.api.table.type.SeaTunnelRow;

import org.junit.jupiter.api.Assertions;
import org.junit.jupiter.api.Test;

import com.sun.net.httpserver.HttpServer;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.InputStream;
import java.io.ObjectInputStream;
import java.io.ObjectOutputStream;
import java.lang.reflect.Constructor;
import java.net.InetSocketAddress;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.ServiceLoader;

class StxPreviewSinkCompatTest {

    @Test
    void testPrebuiltJarLoadedAndFullLifecycleWorks() throws Exception {
        String expectedJarPath = System.getProperty("stx.preview.sink.jar");
        Assertions.assertNotNull(expectedJarPath);
        File jarFile = new File(expectedJarPath);
        Assertions.assertTrue(
                jarFile.isFile(), "Expected prebuilt jar at " + jarFile.getAbsolutePath());

        TableSinkFactory<?, ?, ?, ?> factory = null;
        for (Factory candidate : ServiceLoader.load(Factory.class)) {
            if ("StxPreview".equals(candidate.factoryIdentifier())) {
                factory = (TableSinkFactory<?, ?, ?, ?>) candidate;
                break;
            }
        }
        Assertions.assertNotNull(factory, "StxPreview factory not found via ServiceLoader");
        URL location = factory.getClass().getProtectionDomain().getCodeSource().getLocation();
        Assertions.assertTrue(
                location.toString().endsWith(".jar"),
                "Factory must be loaded from prebuilt jar, got: " + location);
        Assertions.assertFalse(factory.optionRule().getRequiredOptions().isEmpty());

        final List<String> payloads = Collections.synchronizedList(new ArrayList<String>());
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
                    payloads.add(new String(raw, StandardCharsets.UTF_8));
                    byte[] resp = "{\"data\":{\"collected\":true}}".getBytes(StandardCharsets.UTF_8);
                    exchange.sendResponseHeaders(200, resp.length);
                    exchange.getResponseBody().write(resp);
                    exchange.close();
                });
        server.start();
        try {
            String url = "http://127.0.0.1:" + server.getAddress().getPort() + "/collect";
            Map<String, Object> configMap = new LinkedHashMap<>();
            configMap.put("url", url);
            configMap.put("row_limit", 100);
            configMap.put("batch_size", 1);

            CatalogTable table = createSampleTable();
            SeaTunnelSink<?, ?, ?, ?> sink =
                    factory.createSink(
                                    new TableSinkFactoryContext(
                                            table,
                                            ReadonlyConfig.fromMap(configMap),
                                            Thread.currentThread().getContextClassLoader()))
                            .createSink();

            Assertions.assertTrue(sink instanceof SupportMultiTableSink);
            Assertions.assertTrue(sink instanceof SupportSchemaEvolutionSink);
            Assertions.assertEquals(
                    Arrays.asList(SchemaChangeType.values()),
                    ((SupportSchemaEvolutionSink) sink).supports());

            ByteArrayOutputStream baos = new ByteArrayOutputStream();
            try (ObjectOutputStream oos = new ObjectOutputStream(baos)) {
                oos.writeObject(sink);
            }
            SeaTunnelSink<?, ?, ?, ?> deserialized;
            try (ObjectInputStream ois =
                    new ObjectInputStream(new ByteArrayInputStream(baos.toByteArray()))) {
                deserialized = (SeaTunnelSink<?, ?, ?, ?>) ois.readObject();
            }

            @SuppressWarnings("unchecked")
            SinkWriter<SeaTunnelRow, ?, ?> writer =
                    (SinkWriter<SeaTunnelRow, ?, ?>) deserialized.createWriter(null);
            Assertions.assertTrue(writer instanceof SupportSchemaEvolutionSinkWriter);
            SupportSchemaEvolutionSinkWriter schemaWriter =
                    (SupportSchemaEvolutionSinkWriter) writer;

            for (RowKind kind :
                    Arrays.asList(
                            RowKind.INSERT,
                            RowKind.UPDATE_BEFORE,
                            RowKind.UPDATE_AFTER,
                            RowKind.DELETE)) {
                SeaTunnelRow row = new SeaTunnelRow(new Object[] {1L, "n"});
                row.setTableId("db.t1");
                row.setRowKind(kind);
                writer.write(row);
            }

            TableIdentifier tableId = table.getTableId();
            PhysicalColumn extraCol =
                    PhysicalColumn.of("remark", BasicType.STRING_TYPE, 64L, true, null, null);
            AlterTableAddColumnEvent add = AlterTableAddColumnEvent.add(tableId, extraCol);
            add.setStatement("ALTER TABLE db.t1 ADD COLUMN remark VARCHAR(64)");
            schemaWriter.applySchemaChange(add);

            SeaTunnelRow postAdd = new SeaTunnelRow(new Object[] {2L, "n2", "vip"});
            postAdd.setTableId("db.t1");
            postAdd.setRowKind(RowKind.INSERT);
            writer.write(postAdd);

            PhysicalColumn renamed =
                    PhysicalColumn.of("title", BasicType.STRING_TYPE, 64L, true, null, null);
            schemaWriter.applySchemaChange(
                    AlterTableChangeColumnEvent.change(tableId, "name", renamed));
            schemaWriter.applySchemaChange(
                    AlterTableModifyColumnEvent.modify(
                            tableId,
                            PhysicalColumn.of(
                                    "remark", BasicType.STRING_TYPE, 255L, true, null, null)));
            schemaWriter.applySchemaChange(new AlterTableDropColumnEvent(tableId, "remark"));

            SeaTunnelRow postDrop = new SeaTunnelRow(new Object[] {3L, "title3"});
            postDrop.setTableId("db.t1");
            postDrop.setRowKind(RowKind.INSERT);
            writer.write(postDrop);
            writer.prepareCommit();

            String combined = String.join("\n", payloads);
            Assertions.assertTrue(combined.contains("\"row_kind\":\"+I\""));
            Assertions.assertTrue(combined.contains("\"row_kind\":\"-U\""));
            Assertions.assertTrue(combined.contains("\"row_kind\":\"+U\""));
            Assertions.assertTrue(combined.contains("\"row_kind\":\"-D\""));
            Assertions.assertTrue(combined.contains("\"event_type\":\"ADD_COLUMN\""));
            Assertions.assertTrue(combined.contains("\"remark\":\"vip\""));
            Assertions.assertTrue(combined.contains("\"event_type\":\"RENAME_COLUMN\""));
            Assertions.assertTrue(combined.contains("\"event_type\":\"MODIFY_COLUMN\""));
            Assertions.assertTrue(combined.contains("\"event_type\":\"DROP_COLUMN\""));
            Assertions.assertTrue(combined.contains("\"title\":\"title3\""));

            payloads.clear();
            int exercisedMask = exerciseOptionalEpoch3Events(schemaWriter, tableId, table);
            writer.close();
            if ((exercisedMask & 1) != 0) {
                String epoch3Combined = String.join("\n", payloads);
                Assertions.assertTrue(
                        epoch3Combined.contains("\"event_type\":\"ALTER_TABLE_COMMENT\""));
            }
            if ((exercisedMask & 2) != 0) {
                String epoch3Combined = String.join("\n", payloads);
                Assertions.assertTrue(epoch3Combined.contains("\"is_restore\":true"));
            }
        } finally {
            server.stop(0);
        }
    }

    private static int exerciseOptionalEpoch3Events(
            SupportSchemaEvolutionSinkWriter writer, TableIdentifier tableId, CatalogTable table)
            throws Exception {
        int mask = 0;
        try {
            Class<?> commentClazz =
                    Class.forName(
                            "org.apache.seatunnel.api.table.schema.event.AlterTableCommentEvent");
            Constructor<?> ctor =
                    commentClazz.getConstructor(
                            TableIdentifier.class, String.class, String.class);
            SchemaChangeEvent commentEvent =
                    (SchemaChangeEvent) ctor.newInstance(tableId, null, "table comment");
            writer.applySchemaChange(commentEvent);
            mask |= 1;
        } catch (ClassNotFoundException ignored) {
        }

        try {
            Class<?> restoreClazz =
                    Class.forName(
                            "org.apache.seatunnel.api.table.schema.event.RestoreTableSchemaEvent");
            Constructor<?> ctor = restoreClazz.getConstructor(CatalogTable.class);
            SchemaChangeEvent restoreEvent = (SchemaChangeEvent) ctor.newInstance(table);
            writer.applySchemaChange(restoreEvent);
            mask |= 2;
        } catch (ClassNotFoundException ignored) {
        }
        return mask;
    }

    private static CatalogTable createSampleTable() {
        TableIdentifier identifier = TableIdentifier.of("default", TablePath.of("db", "t1"));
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
                                                64L,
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

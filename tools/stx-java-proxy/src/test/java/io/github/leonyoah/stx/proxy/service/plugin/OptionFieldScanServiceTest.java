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

package io.github.leonyoah.stx.proxy.service.plugin;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class OptionFieldScanServiceTest {

    private final OptionFieldScanService service = new OptionFieldScanService();

    @Test
    void matchesCandidateScopesFakeSourceAwayFromSinkAndOtherConnectors() {
        String factory = "org.apache.seatunnel.connectors.seatunnel.fake.source.FakeSourceFactory";

        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/fake/config/FakeSourceOptions.class",
                        "source",
                        factory));
        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/api/options/SourceConnectorCommonOptions.class",
                        "source",
                        factory));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/jdbc/config/JdbcSinkOptions.class",
                        "source",
                        factory));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/api/options/SinkConnectorCommonOptions.class",
                        "source",
                        factory));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/api/options/EnvCommonOptions.class",
                        "source",
                        factory));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/format/json/JsonFormatOptions.class",
                        "source",
                        factory));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/engine/common/config/server/ServerConfigOptions.class",
                        "source",
                        factory));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/shade/com/google/protobuf/DescriptorProtos$FieldOptions.class",
                        "source",
                        factory));
    }

    @Test
    void matchesCandidateSeparatesSourceAndSinkInsideSameConnectorJar() {
        String jdbcSource =
                "org.apache.seatunnel.connectors.seatunnel.jdbc.source.JdbcSourceFactory";
        String jdbcSink = "org.apache.seatunnel.connectors.seatunnel.jdbc.sink.JdbcSinkFactory";

        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/jdbc/config/JdbcCommonOptions.class",
                        "source",
                        jdbcSource));
        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/jdbc/config/JdbcSourceOptions.class",
                        "source",
                        jdbcSource));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/jdbc/config/JdbcSinkOptions.class",
                        "source",
                        jdbcSource));

        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/jdbc/config/JdbcCommonOptions.class",
                        "sink",
                        jdbcSink));
        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/jdbc/config/JdbcSinkOptions.class",
                        "sink",
                        jdbcSink));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/jdbc/config/JdbcSourceOptions.class",
                        "sink",
                        jdbcSink));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/seatunnel/common/source/reader/SourceReaderOptions.class",
                        "sink",
                        jdbcSink));
    }

    @Test
    void matchesCandidateScopesCdcAndTransformPackages() {
        String mysqlCdc =
                "org.apache.seatunnel.connectors.cdc.mysql.source.MySqlIncrementalSourceFactory";
        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/cdc/base/option/JdbcSourceOptions.class",
                        "source",
                        mysqlCdc));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/connectors/cdc/postgres/config/PostgresSourceOptions.class",
                        "source",
                        mysqlCdc));

        String sqlTransform = "org.apache.seatunnel.transform.sql.SQLTransformFactory";
        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/transform/sql/SQLTransformOptions.class",
                        "transform",
                        sqlTransform));
        assertTrue(
                service.matchesCandidate(
                        "org/apache/seatunnel/transform/common/CommonTransformOptions.class",
                        "transform",
                        sqlTransform));
        assertFalse(
                service.matchesCandidate(
                        "org/apache/seatunnel/transform/llm/LLMTransformOptions.class",
                        "transform",
                        sqlTransform));
    }

    @Test
    void resolveScanLocationsOnlyScansFactoryJarWhenSeatunnelHomeContainsManyJars(
            @TempDir Path tempDir) throws Exception {
        Path fakeJar = Files.createFile(tempDir.resolve("connector-fake.jar"));
        Path jdbcJar = Files.createFile(tempDir.resolve("connector-jdbc.jar"));
        PluginRuntimeService.PluginExecutionContext context =
                new PluginRuntimeService.PluginExecutionContext(
                        "source",
                        Arrays.asList(fakeJar.toString(), jdbcJar.toString()),
                        getClass().getClassLoader(),
                        null,
                        "fp",
                        "seatunnel_home",
                        Collections.emptyList());

        List<String> locations = service.resolveScanLocations(fakeJar.toUri().toString(), context);
        assertEquals(Collections.singletonList(fakeJar.toUri().toString()), locations);
    }
}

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

import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import io.github.leonyoah.stx.proxy.service.support.ProxyException;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Collections;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ConfigDefaultsServiceTest {

    @TempDir Path tempDir;

    @Test
    @SuppressWarnings("unchecked")
    void readsAllowedDefaultsAndSkipsMissingFiles() throws Exception {
        Path configDir = Files.createDirectories(tempDir.resolve("config"));
        Files.write(
                configDir.resolve("seatunnel.yaml"),
                "seatunnel:\n  engine:\n    backup-count: 1\n".getBytes(StandardCharsets.UTF_8));
        Files.write(
                configDir.resolve("jvm_options"),
                "-Xms1g\n-Xmx1g\n".getBytes(StandardCharsets.UTF_8));
        Files.write(
                configDir.resolve("secret.key"), "do-not-expose".getBytes(StandardCharsets.UTF_8));

        ConfigDefaultsService service = new ConfigDefaultsService(tempDir);
        Map<String, Object> result = service.readDefaults(Collections.emptyMap());

        assertEquals(Boolean.TRUE, result.get("ok"));
        Map<String, String> files = (Map<String, String>) result.get("files");
        assertEquals(2, files.size());
        assertTrue(files.get("seatunnel.yaml").contains("backup-count: 1"));
        assertTrue(files.get("jvm_options").contains("-Xmx1g"));
        assertFalse(files.containsKey("secret.key"));
    }

    @Test
    void rejectsPathTraversalAndUnsupportedFiles() {
        ConfigDefaultsService service = new ConfigDefaultsService(tempDir);
        ProxyException traversal =
                assertThrows(
                        ProxyException.class,
                        () ->
                                service.readDefaults(
                                        Collections.singletonMap(
                                                "files",
                                                Collections.singletonList("../etc/passwd"))));
        assertEquals(400, traversal.getStatusCode());

        ProxyException unsupported =
                assertThrows(
                        ProxyException.class,
                        () ->
                                service.readDefaults(
                                        Collections.singletonMap(
                                                "files", Collections.singletonList("secret.key"))));
        assertEquals(400, unsupported.getStatusCode());
    }
}

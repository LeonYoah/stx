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

import org.junit.jupiter.api.Assertions;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.Disabled;
import org.junit.jupiter.api.Test;

import io.github.leonyoah.stx.proxy.model.DagParseResult;
import io.github.leonyoah.stx.proxy.model.DatasetDag;
import io.github.leonyoah.stx.proxy.model.ProxyEdge;
import io.github.leonyoah.stx.proxy.model.ProxyNode;
import io.github.leonyoah.stx.proxy.service.support.ProxyException;

import java.lang.reflect.Field;
import java.nio.file.Paths;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

public class PreviewConfigServiceTest {

    @BeforeAll
    static void setUpSeatunnelHome() {
        System.setProperty("SEATUNNEL_HOME", "/opt/seatunnel-2.3.13-new");
    }

    @Test
    public void testDeriveSourcePreviewFromJdbcGraph() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("content", jdbcSingleTableConfig());
        request.put("contentFormat", "hocon");
        request.put("httpSink", httpSink("https://proxy.example.com/source-preview"));
        request.put("platformJobId", "preview-1");
        request.put("engineJobId", "preview-1");
        request.put("previewRowLimit", 200);
        request.put("outputFormat", "json");

        Map<String, Object> response = previewConfigService.deriveSourcePreview(request);
        Assertions.assertEquals(Boolean.TRUE, response.get("ok"));

        String content = String.valueOf(response.get("content"));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Metadata\""));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Http\""));
        Assertions.assertTrue(content.contains("__st_preview_source_0"));
        Assertions.assertTrue(content.contains("platform_job_id=preview-1"));
        Assertions.assertTrue(content.contains("row_limit=200"));
        DatasetDag graph = (DatasetDag) response.get("graph");
        Assertions.assertNotNull(graph);
    }

    @Test
    @Disabled(
            "Manual JDBC transform scenario: depends on local MySQL fixture and transform plugin availability.")
    public void testDeriveTransformPreviewFromJdbcGraph() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(2, 2, 1);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put(
                "content",
                String.join(
                        "\n",
                        "env {",
                        "  job.mode = \"batch\"",
                        "}",
                        "source {",
                        "  Jdbc {",
                        "    plugin_output = \"users_src\"",
                        "    url = \"jdbc:mysql://127.0.0.1:3307/seatunnel_demo\"",
                        "    username = \"root\"",
                        "    password = \"seatunnel\"",
                        "    driver = \"com.mysql.cj.jdbc.Driver\"",
                        "    table_path = \"seatunnel_demo.users\"",
                        "  }",
                        "",
                        "  Jdbc {",
                        "    plugin_output = \"orders_src\"",
                        "    url = \"jdbc:mysql://127.0.0.1:3307/seatunnel_demo\"",
                        "    username = \"root\"",
                        "    password = \"seatunnel\"",
                        "    driver = \"com.mysql.cj.jdbc.Driver\"",
                        "    table_path = \"seatunnel_demo.orders\"",
                        "  }",
                        "}",
                        "transform {",
                        "  Sql {",
                        "    plugin_input = [\"users_src\", \"orders_src\"]",
                        "    plugin_output = \"joined\"",
                        "    query = \"select * from users_src\"",
                        "  }",
                        "  Sql {",
                        "    plugin_input = [\"joined\"]",
                        "    plugin_output = \"cleaned\"",
                        "    query = \"select * from joined\"",
                        "  }",
                        "}",
                        "sink {",
                        "  Console {",
                        "    plugin_input = [\"cleaned\"]",
                        "  }",
                        "}"));
        request.put("contentFormat", "hocon");
        request.put("transformIndex", 0);
        request.put("httpSink", httpSink("https://proxy.example.com/transform-preview"));
        request.put("envOverrides", singletonMap("job.mode", "BATCH"));

        Map<String, Object> response = previewConfigService.deriveTransformPreview(request);
        Assertions.assertEquals(Boolean.TRUE, response.get("ok"));

        String content = String.valueOf(response.get("content"));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Sql\""));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Metadata\""));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Http\""));
        Assertions.assertFalse(content.contains("\"plugin_name\" : \"Console\""));
    }

    @Test
    public void testDeriveSourcePreviewAsHocon() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("content", jdbcSingleTableConfig());
        request.put("contentFormat", "hocon");
        request.put("httpSink", httpSink("https://proxy.example.com/source-preview"));
        request.put("outputFormat", "hocon");

        Map<String, Object> response = previewConfigService.deriveSourcePreview(request);

        Assertions.assertEquals("hocon", response.get("contentFormat"));
        String content = String.valueOf(response.get("content"));
        Assertions.assertTrue(content.contains("Metadata {"));
        Assertions.assertTrue(content.contains("Http {"));
    }

    @Test
    @SuppressWarnings("unchecked")
    public void testDeriveUnifiedPreviewWithStxPreviewAndTransform() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("content", jdbcTransformConfig(""));
        request.put("contentFormat", "hocon");
        request.put("httpSink", httpSink("https://proxy.example.com/api/v1/sync/preview/collect"));
        request.put(
                "previewSink",
                stxPreviewSink(
                        "https://proxy.example.com/api/v1/sync/preview/collect",
                        "/usr/local/lib/stx-agent/stx-preview-sink.jar"));
        request.put("platformJobId", "preview-unified-1");
        request.put("engineJobId", "preview-unified-1");
        request.put("previewRowLimit", 150);
        request.put("outputFormat", "json");

        Map<String, Object> response = previewConfigService.deriveUnifiedPreview(request);
        Assertions.assertEquals(Boolean.TRUE, response.get("ok"));
        Assertions.assertEquals("unified_preview", response.get("mode"));

        String content = String.valueOf(response.get("content"));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Sql\""));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"StxPreview\""));
        Assertions.assertFalse(content.contains("\"plugin_name\":\"Metadata\""));
        Assertions.assertFalse(content.contains("\"plugin_name\":\"Http\""));
        Assertions.assertFalse(content.contains("\"plugin_name\":\"Console\""));
        Assertions.assertTrue(content.contains("platform_job_id=preview-unified-1"));
        Assertions.assertTrue(content.contains("row_limit=150"));
        Assertions.assertFalse(content.contains("jarPath"));

        Map<String, Object> config = (Map<String, Object>) response.get("config");
        Map<String, Object> env = (Map<String, Object>) config.get("env");
        Assertions.assertEquals(
                "file:///usr/local/lib/stx-agent/stx-preview-sink.jar", env.get("jars"));
    }

    @Test
    @SuppressWarnings("unchecked")
    public void testDeriveUnifiedPreviewMergesAndDeduplicatesEnvJars() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put(
                "content",
                jdbcTransformConfig(
                        "  jars = \"file:///opt/custom.jar, file:///opt/stx/stx-preview-sink.jar\"\n"));
        request.put("contentFormat", "hocon");
        request.put("httpSink", httpSink("https://proxy.example.com/api/v1/sync/preview/collect"));
        request.put(
                "previewSink",
                stxPreviewSink(
                        "https://proxy.example.com/api/v1/sync/preview/collect",
                        "/opt/stx/stx-preview-sink.jar"));
        request.put("outputFormat", "json");

        Map<String, Object> response = previewConfigService.deriveUnifiedPreview(request);
        Map<String, Object> config = (Map<String, Object>) response.get("config");
        Map<String, Object> env = (Map<String, Object>) config.get("env");
        Assertions.assertEquals(
                "file:///opt/custom.jar;file:///opt/stx/stx-preview-sink.jar", env.get("jars"));
    }

    @Test
    public void testDeriveUnifiedPreviewFallsBackToHttpWithoutPreviewSink() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("content", jdbcTransformConfig(""));
        request.put("contentFormat", "hocon");
        request.put("httpSink", httpSink("https://proxy.example.com/api/v1/sync/preview/collect"));
        request.put("outputFormat", "json");

        Map<String, Object> response = previewConfigService.deriveUnifiedPreview(request);
        Assertions.assertEquals("unified_preview", response.get("mode"));
        String content = String.valueOf(response.get("content"));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Sql\""));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Metadata\""));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Http\""));
        Assertions.assertFalse(content.contains("\"plugin_name\":\"StxPreview\""));
    }

    @Test
    public void testDeriveSourcePreviewWithTransformsIncludesWholeGraph() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("content", jdbcTransformConfig(""));
        request.put("contentFormat", "hocon");
        request.put("httpSink", httpSink("https://proxy.example.com/source-preview"));
        request.put("outputFormat", "json");

        Map<String, Object> response = previewConfigService.deriveSourcePreview(request);
        Assertions.assertEquals("graph_preview", response.get("mode"));
        String content = String.valueOf(response.get("content"));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Sql\""));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"Metadata\""));
    }

    @Test
    public void testDeriveUnifiedPreviewSingleSourceWithoutExplicitPluginOutput() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 0, 1);
        String config =
                String.join(
                        "\n",
                        "env {",
                        "  job.mode = \"batch\"",
                        "}",
                        "source {",
                        "  FakeSource {",
                        "    row.num = 5",
                        "  }",
                        "}",
                        "sink {",
                        "  Console {",
                        "  }",
                        "}");
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("content", config);
        request.put("contentFormat", "hocon");
        request.put(
                "previewSink",
                stxPreviewSink(
                        "https://proxy.example.com/api/v1/sync/preview/collect",
                        "/opt/stx/stx-preview-sink.jar"));
        request.put("outputFormat", "json");

        Map<String, Object> response = previewConfigService.deriveUnifiedPreview(request);
        String content = String.valueOf(response.get("content"));
        Assertions.assertTrue(content.contains("__st_preview_source_0"));
        Assertions.assertTrue(content.contains("\"plugin_name\":\"StxPreview\""));
    }

    @Test
    @SuppressWarnings("unchecked")
    public void testDeriveUnifiedPreviewSimpleGraphWithSingleTransformWithoutPluginIO() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        String config =
                String.join(
                        "\n",
                        "env {",
                        "  job.mode = \"batch\"",
                        "}",
                        "source {",
                        "  FakeSource {",
                        "    row.num = 5",
                        "  }",
                        "}",
                        "transform {",
                        "  Filter {",
                        "    include_fields = [\"id\"]",
                        "  }",
                        "}",
                        "sink {",
                        "  Console {",
                        "  }",
                        "}");

        Map<String, Object> fallbackReq = new LinkedHashMap<>();
        fallbackReq.put("content", config);
        fallbackReq.put("contentFormat", "hocon");
        fallbackReq.put(
                "httpSink", httpSink("https://proxy.example.com/api/v1/sync/preview/collect"));
        fallbackReq.put("outputFormat", "json");

        Map<String, Object> fallbackResp = previewConfigService.deriveUnifiedPreview(fallbackReq);
        Assertions.assertEquals("http_fallback", fallbackResp.get("preview_sink_mode"));
        Map<String, Object> fallbackCfg = (Map<String, Object>) fallbackResp.get("config");
        List<Map<String, Object>> fallbackSources =
                (List<Map<String, Object>>) fallbackCfg.get("source");
        List<Map<String, Object>> fallbackTransforms =
                (List<Map<String, Object>>) fallbackCfg.get("transform");
        List<Map<String, Object>> fallbackSinks =
                (List<Map<String, Object>>) fallbackCfg.get("sink");
        Assertions.assertEquals(
                "__st_preview_source_0", fallbackSources.get(0).get("plugin_output"));
        Assertions.assertEquals(
                Collections.singletonList("__st_preview_source_0"),
                fallbackTransforms.get(0).get("plugin_input"));
        Assertions.assertEquals(
                "__st_preview_transform_0", fallbackTransforms.get(0).get("plugin_output"));
        Assertions.assertEquals(
                Collections.singletonList("__st_preview_transform_0"),
                fallbackTransforms.get(1).get("plugin_input"));
        Assertions.assertEquals("Metadata", fallbackTransforms.get(1).get("plugin_name"));
        Assertions.assertEquals("Http", fallbackSinks.get(0).get("plugin_name"));

        Map<String, Object> stxReq = new LinkedHashMap<>();
        stxReq.put("content", config);
        stxReq.put("contentFormat", "hocon");
        stxReq.put(
                "previewSink",
                stxPreviewSink(
                        "https://proxy.example.com/api/v1/sync/preview/collect",
                        "/opt/stx/stx-preview-sink.jar"));
        stxReq.put("outputFormat", "json");
        Map<String, Object> stxResp = previewConfigService.deriveUnifiedPreview(stxReq);
        Assertions.assertEquals("stx_preview", stxResp.get("preview_sink_mode"));
        Map<String, Object> stxCfg = (Map<String, Object>) stxResp.get("config");
        List<Map<String, Object>> stxSinks = (List<Map<String, Object>>) stxCfg.get("sink");
        Assertions.assertEquals("StxPreview", stxSinks.get(0).get("plugin_name"));
        Assertions.assertEquals(
                Collections.singletonList("__st_preview_transform_0"),
                stxSinks.get(0).get("plugin_input"));
    }

    @Test
    @SuppressWarnings("unchecked")
    public void
            testDeriveUnifiedPreviewSimpleGraphHonorsExplicitUpstreamOutputWhenSinkOmitsInput() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 1, 1);
        String config =
                String.join(
                        "\n",
                        "env { job.mode = \"batch\" }",
                        "source { FakeSource { plugin_output = \"src_tbl\" } }",
                        "transform { Filter { plugin_input = [\"src_tbl\"]\n plugin_output = \"tr_tbl\" } }",
                        "sink { Console {} }");
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("content", config);
        request.put("contentFormat", "hocon");
        request.put(
                "previewSink",
                stxPreviewSink(
                        "https://proxy.example.com/api/v1/sync/preview/collect",
                        "/opt/stx/stx-preview-sink.jar"));
        request.put("outputFormat", "json");

        Map<String, Object> response = previewConfigService.deriveUnifiedPreview(request);
        Map<String, Object> cfg = (Map<String, Object>) response.get("config");
        List<Map<String, Object>> sinks = (List<Map<String, Object>>) cfg.get("sink");
        Assertions.assertEquals(
                Collections.singletonList("tr_tbl"), sinks.get(0).get("plugin_input"));
    }

    @Test
    @SuppressWarnings("unchecked")
    public void testResolvePreviewSinkJarUriEscapesRelativePathAndRejectsUnsafeInputs() {
        PreviewConfigService previewConfigService = previewServiceWithStubDag(1, 0, 1);
        String config =
                "env { job.mode = \"batch\" }\nsource { FakeSource {} }\nsink { Console {} }";

        Map<String, Object> relReq = new LinkedHashMap<>();
        relReq.put("content", config);
        relReq.put("contentFormat", "hocon");
        relReq.put(
                "previewSink",
                stxPreviewSink(
                        "https://proxy.example.com/api/v1/sync/preview/collect",
                        "lib/my preview.jar"));
        relReq.put("outputFormat", "json");
        Map<String, Object> relResp = previewConfigService.deriveUnifiedPreview(relReq);
        Map<String, Object> env =
                (Map<String, Object>) ((Map<String, Object>) relResp.get("config")).get("env");
        String expectedUri =
                Paths.get("lib/my preview.jar").toAbsolutePath().normalize().toUri().toString();
        Assertions.assertEquals(expectedUri, env.get("jars"));

        for (String badJar :
                Arrays.asList(
                        "http://evil.example.com/x.jar",
                        "/opt/stx/a.jar;file:///etc/passwd.jar",
                        "/opt/stx/../secret.jar",
                        "/opt/stx/not-a-jar.txt")) {
            Map<String, Object> badReq = new LinkedHashMap<>();
            badReq.put("content", config);
            badReq.put("contentFormat", "hocon");
            badReq.put(
                    "previewSink",
                    stxPreviewSink(
                            "https://proxy.example.com/api/v1/sync/preview/collect", badJar));
            Assertions.assertThrows(
                    ProxyException.class,
                    () -> previewConfigService.deriveUnifiedPreview(badReq),
                    "expected rejection for " + badJar);
        }
    }

    private String jdbcTransformConfig(String envExtraLines) {
        return String.join(
                "\n",
                "env {",
                "  job.mode = \"batch\"",
                envExtraLines.isEmpty() ? "" : envExtraLines.trim(),
                "}",
                "source {",
                "  Jdbc {",
                "    plugin_output = \"users_src\"",
                "    url = \"jdbc:mysql://127.0.0.1:3307/seatunnel_demo\"",
                "    username = \"root\"",
                "    password = \"seatunnel\"",
                "    driver = \"com.mysql.cj.jdbc.Driver\"",
                "    table_path = \"seatunnel_demo.users\"",
                "  }",
                "}",
                "transform {",
                "  Sql {",
                "    plugin_input = [\"users_src\"]",
                "    plugin_output = \"cleaned\"",
                "    query = \"select * from users_src\"",
                "  }",
                "}",
                "sink {",
                "  Console {",
                "    plugin_input = [\"cleaned\"]",
                "  }",
                "}");
    }

    private String jdbcSingleTableConfig() {
        return String.join(
                "\n",
                "env {",
                "  job.mode = \"batch\"",
                "}",
                "source {",
                "  Jdbc {",
                "    plugin_output = \"users_src\"",
                "    url = \"jdbc:mysql://127.0.0.1:3307/seatunnel_demo\"",
                "    username = \"root\"",
                "    password = \"seatunnel\"",
                "    driver = \"com.mysql.cj.jdbc.Driver\"",
                "    table_path = \"seatunnel_demo.users\"",
                "  }",
                "}",
                "sink {",
                "  Jdbc {",
                "    plugin_input = [\"users_src\"]",
                "    url = \"jdbc:mysql://127.0.0.1:3307/demo2\"",
                "    username = \"root\"",
                "    password = \"seatunnel\"",
                "    driver = \"com.mysql.cj.jdbc.Driver\"",
                "    database = \"demo2\"",
                "    table = \"archive_${table_name}\"",
                "    generate_sink_sql = true",
                "  }",
                "}");
    }

    private Map<String, Object> httpSink(String url) {
        Map<String, Object> sink = new LinkedHashMap<>();
        sink.put("url", url);
        sink.put("array_mode", false);
        return sink;
    }

    private Map<String, Object> stxPreviewSink(String url, String jarPath) {
        Map<String, Object> sink = new LinkedHashMap<>();
        sink.put("url", url);
        sink.put("jarPath", jarPath);
        sink.put("headers", singletonMap("X-Preview-Token", "tok-1"));
        sink.put("row_limit", 150);
        return sink;
    }

    private Map<String, Object> singletonMap(String key, Object value) {
        Map<String, Object> map = new LinkedHashMap<>();
        map.put(key, value);
        return map;
    }

    private PreviewConfigService previewServiceWithStubDag(
            int sourceCount, int transformCount, int sinkCount) {
        PreviewConfigService service = new PreviewConfigService();
        ConfigResourceService stubbedConfigResourceService =
                new ConfigResourceService() {
                    @Override
                    public DagParseResult inspectDag(Map<String, Object> request) {
                        return new DagParseResult(
                                true,
                                true,
                                sourceCount,
                                transformCount,
                                sinkCount,
                                Collections.emptyList(),
                                new DatasetDag(
                                        Collections.<ProxyNode>emptyList(),
                                        Collections.<ProxyEdge>emptyList()));
                    }
                };
        try {
            Field field = PreviewConfigService.class.getDeclaredField("configResourceService");
            field.setAccessible(true);
            field.set(service, stubbedConfigResourceService);
        } catch (ReflectiveOperationException e) {
            throw new RuntimeException("Unable to inject stubbed ConfigResourceService", e);
        }
        return service;
    }
}

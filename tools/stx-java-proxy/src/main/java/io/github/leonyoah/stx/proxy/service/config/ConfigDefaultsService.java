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

import io.github.leonyoah.stx.proxy.service.support.ProxyException;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * 读取当前 SeaTunnel 发行版 / 镜像内置默认配置文件内容，供 STX Application 模板托管 ConfigMap 编辑器初始化使用。 Reads default
 * configuration files bundled inside the SeaTunnel distribution / container image to bootstrap
 * STX-managed ConfigMap editing for Kubernetes Application templates.
 */
public class ConfigDefaultsService {

    /**
     * 允许读取的配置文件白名单，严格防止任意文件系统读取。 Strict allowlist of readable config filenames to prevent arbitrary
     * file disclosure.
     */
    public static final List<String> ALLOWED_FILES =
            Collections.unmodifiableList(
                    Arrays.asList(
                            "seatunnel.yaml",
                            "log4j2_client.properties",
                            "log4j2.properties",
                            "jvm_options",
                            "jvm_master_options",
                            "jvm_worker_options",
                            "hazelcast-master.yaml",
                            "hazelcast-worker.yaml",
                            "hazelcast.yaml"));

    private static final Set<String> ALLOWED_SET = new LinkedHashSet<>(ALLOWED_FILES);

    private final Path seatunnelHomeOverride;

    public ConfigDefaultsService() {
        this(null);
    }

    ConfigDefaultsService(Path seatunnelHomeOverride) {
        this.seatunnelHomeOverride = seatunnelHomeOverride;
    }

    public Map<String, Object> readDefaults(Map<String, Object> request) {
        Path home = resolveSeatunnelHome();
        Path configDir = home.resolve("config").normalize();
        List<String> requested = extractRequestedNames(request);

        Map<String, String> files = new LinkedHashMap<>();
        for (String name : requested) {
            if (!ALLOWED_SET.contains(name)) {
                throw new ProxyException(400, "Unsupported default config file: " + name);
            }
            Path target = configDir.resolve(name).normalize();
            if (!target.startsWith(configDir)) {
                throw new ProxyException(400, "Invalid config file path: " + name);
            }
            if (Files.isRegularFile(target) && Files.isReadable(target)) {
                try {
                    files.put(name, new String(Files.readAllBytes(target), StandardCharsets.UTF_8));
                } catch (IOException e) {
                    throw new ProxyException(
                            500,
                            "Failed to read default config file " + name + ": " + e.getMessage(),
                            e);
                }
            }
        }

        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", true);
        result.put("seatunnelHome", home.toString());
        result.put("files", files);
        return result;
    }

    private Path resolveSeatunnelHome() {
        if (seatunnelHomeOverride != null) {
            return seatunnelHomeOverride.toAbsolutePath().normalize();
        }
        String candidate = System.getProperty("stx.java.proxy.seatunnel.home");
        if (candidate == null || candidate.trim().isEmpty()) {
            candidate = System.getProperty("SEATUNNEL_HOME");
        }
        if (candidate == null || candidate.trim().isEmpty()) {
            candidate = System.getenv("SEATUNNEL_HOME");
        }
        if (candidate == null || candidate.trim().isEmpty()) {
            candidate = "/opt/seatunnel";
        }
        return Paths.get(candidate.trim()).toAbsolutePath().normalize();
    }

    @SuppressWarnings("unchecked")
    private List<String> extractRequestedNames(Map<String, Object> request) {
        if (request == null || request.isEmpty()) {
            return ALLOWED_FILES;
        }
        Object raw = request.get("files");
        if (raw == null) {
            raw = request.get("names");
        }
        if (raw == null) {
            return ALLOWED_FILES;
        }
        if (!(raw instanceof List<?>)) {
            throw new ProxyException(400, "files must be a string list");
        }
        List<?> list = (List<?>) raw;
        if (list.isEmpty()) {
            return ALLOWED_FILES;
        }
        Set<String> dedup = new LinkedHashSet<>();
        for (Object item : list) {
            if (item == null) {
                continue;
            }
            String name = String.valueOf(item).trim();
            if (name.isEmpty()) {
                continue;
            }
            if (name.contains("/") || name.contains("\\") || name.contains("..")) {
                throw new ProxyException(400, "Invalid config file name: " + name);
            }
            dedup.add(name);
        }
        return dedup.isEmpty() ? ALLOWED_FILES : Arrays.asList(dedup.toArray(new String[0]));
    }
}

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

package io.github.leonyoah.stx.proxy.service.storage;

import org.apache.seatunnel.shade.com.typesafe.config.Config;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigException;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigFactory;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigObject;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigParseOptions;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigResolveOptions;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigSyntax;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigValue;
import org.apache.seatunnel.shade.com.typesafe.config.impl.Parseable;

import io.github.leonyoah.stx.proxy.service.support.ProxyException;
import io.github.leonyoah.stx.proxy.service.support.ProxyRequestUtils;
import io.github.leonyoah.stx.proxy.service.support.StringUtils;

import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.Set;

public class CheckpointSourceActionMatcher {

    public static final class SourceTarget {
        private final int configIndex;
        private final String pluginName;
        private final String actionName;
        private final int incrementalParallelism;

        SourceTarget(int configIndex, String pluginName, String actionName) {
            this(configIndex, pluginName, actionName, 0);
        }

        private SourceTarget(
                int configIndex, String pluginName, String actionName, int incrementalParallelism) {
            this.incrementalParallelism = incrementalParallelism;
            this.configIndex = configIndex;
            this.pluginName = pluginName;
            this.actionName = actionName;
        }

        int incrementalParallelism() {
            return incrementalParallelism;
        }

        public int getConfigIndex() {
            return configIndex;
        }

        public String getPluginName() {
            return pluginName;
        }

        public String getActionName() {
            return actionName;
        }
    }

    public static final class SinkTarget {
        private final int configIndex;
        private final String pluginName;
        private final String actionName;

        SinkTarget(int configIndex, String pluginName, String actionName) {
            this.configIndex = configIndex;
            this.pluginName = pluginName;
            this.actionName = actionName;
        }

        public int getConfigIndex() {
            return configIndex;
        }

        public String getPluginName() {
            return pluginName;
        }

        public String getActionName() {
            return actionName;
        }
    }

    public List<SinkTarget> matchSinks(Map<String, Object> request) {
        Map<String, Object> jobConfigRequest = ProxyRequestUtils.getMap(request, "jobConfig");
        if (jobConfigRequest.isEmpty()) {
            return Collections.emptyList();
        }
        Config config;
        try {
            config = resolveJobConfig(parseJobConfig(jobConfigRequest), jobConfigRequest);
        } catch (Exception e) {
            return Collections.emptyList();
        }
        List<Config> sinks = getConfigList(config, "sink");
        List<SinkTarget> results = new ArrayList<>();
        for (int index = 0; index < sinks.size(); index++) {
            Config sink = sinks.get(index);
            String pluginName =
                    sink.hasPath("plugin_name") ? sink.getString("plugin_name") : "Sink";
            results.add(new SinkTarget(index, pluginName, buildSinkActionName(index, pluginName)));
        }
        return results;
    }

    static String buildSinkActionName(int sinkIndex, String pluginName) {
        return "Sink[" + sinkIndex + "]-" + pluginName;
    }

    public List<SourceTarget> match(Map<String, Object> request) {
        return match(request, null);
    }

    List<SourceTarget> match(Map<String, Object> request, String verifiedJobVersion) {
        Map<String, Object> jobConfigRequest = ProxyRequestUtils.getMap(request, "jobConfig");
        if (jobConfigRequest.isEmpty()) {
            throw new ProxyException(400, "inspect-source-state requires jobConfig");
        }
        Config submitted = parseJobConfig(jobConfigRequest);
        Config config = resolveJobConfig(submitted, jobConfigRequest);
        List<Config> sources = getConfigList(config, "source");
        boolean knownAssignment =
                verifiedJobVersion != null
                        && verifiedJobVersion.matches("v?(2\\.3\\.1[123]|3\\.0\\.0)")
                        && !jobConfigRequest.containsKey("variables")
                        && submitted.isResolved();
        List<Integer> requestedTargets = getIntegerList(request, "sourceTargets");
        Set<Integer> selectedTargets =
                requestedTargets.isEmpty() ? null : new LinkedHashSet<>(requestedTargets);

        List<SourceTarget> results = new ArrayList<>();
        for (int index = 0; index < sources.size(); index++) {
            if (selectedTargets != null && !selectedTargets.contains(index)) {
                continue;
            }
            Config source = sources.get(index);
            String pluginName = source.getString("plugin_name");
            results.add(
                    new SourceTarget(
                            index,
                            pluginName,
                            buildActionName(index, pluginName),
                            knownAssignment ? incrementalParallelism(source) : 0));
        }
        return results;
    }

    private static int incrementalParallelism(Config source) {
        ConfigObject options = source.root();
        ConfigValue raw = options.get("incremental.parallelism");
        if (options.containsKey("incremental")) {
            if (!(options.get("incremental") instanceof ConfigObject)) return 0;
            ConfigObject nested = (ConfigObject) options.get("incremental");
            if (nested.containsKey("parallelism")) {
                if (raw != null) return 0;
                raw = nested.get("parallelism");
            }
        }
        if (raw == null) return 1;
        String value = String.valueOf(raw.unwrapped());
        return value.matches("[1-9][0-9]{0,3}") ? Integer.parseInt(value) : 0;
    }

    static String buildActionName(int sourceIndex, String pluginName) {
        return "Source[" + sourceIndex + "]-" + pluginName;
    }

    private Config parseJobConfig(Map<String, Object> request) {
        String content = ProxyRequestUtils.getOptionalString(request, "content");
        String contentFormat = ProxyRequestUtils.getOptionalString(request, "contentFormat");
        String filePath = ProxyRequestUtils.getOptionalString(request, "filePath");
        if (StringUtils.isNotBlank(filePath)) {
            throw new ProxyException(
                    400, "inspect-source-state does not support jobConfig.filePath");
        }
        if (StringUtils.isBlank(content)) {
            throw new ProxyException(400, "jobConfig.content is required");
        }
        try {
            return ConfigFactory.parseString(
                    sanitizeContent(content), buildParseOptions(contentFormat));
        } catch (ConfigException e) {
            throw new ProxyException(400, "jobConfig parse failed: " + e.getMessage(), e);
        }
    }

    static final java.util.regex.Pattern UNQUOTED_MASK_PATTERN =
            java.util.regex.Pattern.compile("([:=]\\s*)(\\*{2,})([ \\t\\r\\n,]|$)");

    static String sanitizeContent(String content) {
        if (content == null) {
            return "";
        }
        return UNQUOTED_MASK_PATTERN.matcher(content).replaceAll("$1\"$2\"$3");
    }

    private Config resolveJobConfig(Config submitted, Map<String, Object> request) {
        try {
            Map<String, String> variables = extractVariables(request.get("variables"));
            ConfigResolveOptions resolveOptions =
                    ConfigResolveOptions.defaults().setAllowUnresolved(true);
            Config config = submitted.resolve(resolveOptions);
            if (!variables.isEmpty()) {
                Properties properties = new Properties();
                for (Map.Entry<String, String> entry : variables.entrySet()) {
                    properties.setProperty(entry.getKey(), entry.getValue());
                }
                Config variableConfig =
                        Parseable.newProperties(
                                        properties,
                                        ConfigParseOptions.defaults()
                                                .setOriginDescription("proxy variables"))
                                .parse()
                                .toConfig();
                config = config.resolveWith(variableConfig, resolveOptions);
            }
            return config.resolveWith(ConfigFactory.systemProperties(), resolveOptions);
        } catch (ConfigException e) {
            throw new ProxyException(400, "jobConfig parse failed: " + e.getMessage(), e);
        }
    }

    private ConfigParseOptions buildParseOptions(String contentFormat) {
        if (StringUtils.isBlank(contentFormat) || "hocon".equalsIgnoreCase(contentFormat)) {
            return ConfigParseOptions.defaults();
        }
        if ("json".equalsIgnoreCase(contentFormat)) {
            return ConfigParseOptions.defaults().setSyntax(ConfigSyntax.JSON);
        }
        throw new ProxyException(
                400,
                "Unsupported jobConfig.contentFormat: "
                        + contentFormat
                        + ", expected hocon or json");
    }

    private List<Config> getConfigList(Config jobConfig, String path) {
        if (!jobConfig.hasPath(path)) {
            return Collections.emptyList();
        }
        return new ArrayList<>(jobConfig.getConfigList(path));
    }

    private Map<String, String> extractVariables(Object rawVariables) {
        if (rawVariables == null) {
            return Collections.emptyMap();
        }
        if (rawVariables instanceof Map) {
            Map<String, String> result = new LinkedHashMap<>();
            @SuppressWarnings("unchecked")
            Map<String, Object> rawMap = (Map<String, Object>) rawVariables;
            for (Map.Entry<String, Object> entry : rawMap.entrySet()) {
                result.put(
                        entry.getKey(),
                        entry.getValue() == null ? "" : String.valueOf(entry.getValue()));
            }
            return result;
        }
        if (rawVariables instanceof List) {
            Map<String, String> result = new LinkedHashMap<>();
            @SuppressWarnings("unchecked")
            List<Object> items = (List<Object>) rawVariables;
            for (Object item : items) {
                if (item == null) {
                    continue;
                }
                String variable = String.valueOf(item);
                String[] pair = variable.split("=", 2);
                if (pair.length != 2 || StringUtils.isBlank(pair[0])) {
                    throw new ProxyException(
                            400, "Invalid variable, expected key=value: " + variable);
                }
                result.put(pair[0], pair[1]);
            }
            return result;
        }
        throw new ProxyException(400, "jobConfig.variables must be an object or array");
    }

    private List<Integer> getIntegerList(Map<String, Object> request, String key) {
        if (request == null || !request.containsKey(key) || request.get(key) == null) {
            return Collections.emptyList();
        }
        Object value = request.get(key);
        if (!(value instanceof List)) {
            throw new ProxyException(400, "Field '" + key + "' must be an array");
        }
        @SuppressWarnings("unchecked")
        List<Object> rawList = (List<Object>) value;
        List<Integer> result = new ArrayList<>(rawList.size());
        for (Object item : rawList) {
            if (item instanceof Number) {
                result.add(((Number) item).intValue());
            } else {
                result.add(Integer.parseInt(String.valueOf(item)));
            }
        }
        return result;
    }
}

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

import org.apache.seatunnel.shade.com.typesafe.config.Config;

import io.github.leonyoah.stx.proxy.model.JobConfigContext;
import io.github.leonyoah.stx.proxy.service.plugin.PluginClassLoaderUtils;
import io.github.leonyoah.stx.proxy.service.support.ProxyRequestUtils;
import io.github.leonyoah.stx.proxy.service.support.StringUtils;

import java.net.URLClassLoader;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;

public class ConfigValidationService {

    private final JobConfigSupportService jobConfigSupportService;
    private final OptionRuleValidationService optionRuleValidationService;

    public ConfigValidationService() {
        this(new JobConfigSupportService(), new OptionRuleValidationService());
    }

    ConfigValidationService(JobConfigSupportService jobConfigSupportService) {
        this(jobConfigSupportService, null);
    }

    ConfigValidationService(
            JobConfigSupportService jobConfigSupportService,
            OptionRuleValidationService optionRuleValidationService) {
        this.jobConfigSupportService = jobConfigSupportService;
        this.optionRuleValidationService = optionRuleValidationService;
    }

    public Map<String, Object> validate(Map<String, Object> request) {
        return validate(request, ProgressListener.NOOP);
    }

    public Map<String, Object> validate(Map<String, Object> request, ProgressListener listener) {
        boolean testConnection = ProxyRequestUtils.getBoolean(request, "testConnection", false);
        boolean validateOptionRules =
                ProxyRequestUtils.getBoolean(request, "validateOptionRules", !testConnection);
        int timeoutMillis = (int) ProxyRequestUtils.getLong(request, "timeoutMillis", 3500);

        JobConfigContext context = jobConfigSupportService.parseJobContext(request, testConnection);
        List<String> warnings = filterUserVisibleWarnings(context.getWarnings());
        List<String> infos = new ArrayList<>();
        List<String> errors = new ArrayList<>();
        List<Map<String, Object>> checks = new ArrayList<>();

        if (validateOptionRules && optionRuleValidationService != null) {
            optionRuleValidationService.validate(context, errors, warnings);
        }

        boolean allChecksSucceeded = true;
        if (testConnection) {
            checks = testConnections(context, timeoutMillis, listener);
            for (Map<String, Object> check : checks) {
                String status = String.valueOf(check.get("status"));
                if ("failed".equals(status)) {
                    errors.add(
                            String.format(
                                    "%s 连接失败: %s",
                                    StringUtils.defaultIfBlank(
                                            (String) check.get("connectorType"), "未知连接器"),
                                    check.get("message")));
                    allChecksSucceeded = false;
                } else if (ConnectionTestRunner.STATUS_CANCELLED.equals(status)) {
                    errors.add("连接测试已取消。");
                    allChecksSucceeded = false;
                } else if (ConnectionTestRunner.STATUS_INCOMPLETE.equals(status)) {
                    warnings.add(
                            String.format(
                                    "%s 未完成全部表校验: %s",
                                    check.get("connectorType"), check.get("message")));
                } else if (!"success".equals(status)) {
                    String severity = String.valueOf(check.get("severity"));
                    if ("info".equals(severity)) {
                        infos.add(
                                String.format(
                                        "%s 无需连接测试: %s",
                                        check.get("connectorType"), check.get("message")));
                    } else {
                        infos.add(
                                String.format(
                                        "%s 暂未完成连接测试: %s",
                                        check.get("connectorType"), check.get("message")));
                    }
                }
            }
        }

        boolean passed = testConnection ? errors.isEmpty() && allChecksSucceeded : errors.isEmpty();
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", passed);
        result.put("valid", passed);
        result.put("errors", errors);
        result.put("warnings", warnings);
        result.put("infos", infos);
        result.put("checks", checks);
        result.put(
                "summary",
                testConnection
                        ? (passed
                                ? "Config validation and connection test passed."
                                : "Config validation or connection test did not pass.")
                        : "Config validation finished.");
        return result;
    }

    private List<Map<String, Object>> testConnections(
            JobConfigContext context, int timeoutMillis, ProgressListener listener) {
        ClassLoader originalClassLoader = Thread.currentThread().getContextClassLoader();
        URLClassLoader seatunnelHomeClassLoader = null;
        ClassLoader classLoader = originalClassLoader;
        ConnectionTestRunner runner = null;
        try {
            seatunnelHomeClassLoader =
                    jobConfigSupportService.createSeatunnelHomeClassLoader(originalClassLoader);
            if (seatunnelHomeClassLoader != null) {
                classLoader = seatunnelHomeClassLoader;
            }
            List<ConnectionTestRunner.NodeTarget> targets = new ArrayList<>();
            for (int i = 0; i < context.getSources().size(); i++) {
                targets.add(
                        new ConnectionTestRunner.NodeTarget(
                                context.getGraph().getNodes().get(i), context.getSources().get(i)));
            }
            int sinkOffset = context.getSources().size() + context.getTransforms().size();
            for (int i = 0; i < context.getSinks().size(); i++) {
                targets.add(
                        new ConnectionTestRunner.NodeTarget(
                                context.getGraph().getNodes().get(sinkOffset + i),
                                context.getSinks().get(i)));
            }
            runner =
                    new ConnectionTestRunner(
                            classLoader, timeoutMillis, listener, context.getAnalysisParallelism());
            return runner.run(targets);
        } finally {
            releaseWhenProbesFinish(
                    runner != null ? runner.workerCompletions() : new ArrayList<>(),
                    seatunnelHomeClassLoader);
        }
    }

    private static void releaseWhenProbesFinish(
            List<CompletableFuture<Void>> completions, URLClassLoader classLoader) {
        if (classLoader == null) {
            return;
        }
        CompletableFuture.allOf(completions.toArray(new CompletableFuture<?>[0]))
                .whenComplete((ignored, error) -> PluginClassLoaderUtils.closeQuietly(classLoader));
    }

    private List<String> filterUserVisibleWarnings(List<String> warnings) {
        List<String> result = new ArrayList<>();
        for (String warning : warnings) {
            if (StringUtils.startsWith(warning, "Simple graph compatibility linked ")) {
                continue;
            }
            result.add(warning);
        }
        return result;
    }

    private String getRequiredString(Config config, String path) {
        String value = getString(config, path);
        if (StringUtils.isBlank(value)) {
            throw new IllegalArgumentException("Missing required option: " + path);
        }
        return value;
    }

    private String getString(Config config, String path) {
        return config != null && config.hasPath(path) ? config.getString(path) : null;
    }

    private String firstLine(String message) {
        if (StringUtils.isBlank(message)) {
            return "unknown error";
        }
        int newline = message.indexOf('\n');
        if (newline < 0) {
            return message;
        }
        return message.substring(0, newline).trim();
    }
}

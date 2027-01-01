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
import org.apache.seatunnel.shade.com.typesafe.config.ConfigList;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigObject;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigValue;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigValueFactory;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigValueType;

import io.github.leonyoah.stx.proxy.model.ProxyNode;
import io.github.leonyoah.stx.proxy.service.support.StringUtils;

import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;

final class ConnectionTestRunner {

    static final String TABLE_LIST_KEY = "table_list";
    static final int TABLE_BATCH_SIZE = 5;
    static final int BATCH_PARALLELISM = 4;
    static final String STATUS_INCOMPLETE = "incomplete";
    static final String STATUS_CANCELLED = "cancelled";
    static final String TABLE_VERIFYING_PROBE = "dry-run-spi";
    static final long CANCEL_POLL_MILLIS = 100;

    static final class NodeTarget {
        final ProxyNode node;
        final Config config;
        final ClassLoader loader;

        NodeTarget(ProxyNode node, Config config) {
            this(node, config, null);
        }

        NodeTarget(ProxyNode node, Config config, ClassLoader loader) {
            this.loader = loader;
            this.node = node;
            this.config = config;
        }
    }

    static final class Batch {
        final Config config;
        final List<String> tables;

        Batch(Config config, List<String> tables) {
            this.config = config;
            this.tables = tables;
        }
    }

    private static final class NodeWork {
        private final NodeTarget target;
        private final List<Batch> batches;

        private NodeWork(NodeTarget target, List<Batch> batches) {
            this.target = target;
            this.batches = batches;
        }
    }

    private final ClassLoader classLoader;
    private final int timeoutMillis;
    private final ProgressListener listener;
    private final int parallelism;
    private boolean schedulingFinished;
    private final List<CompletableFuture<Void>> workerCompletions =
            Collections.synchronizedList(new ArrayList<>());
    private final List<ConnectionProbeSupport.ProbeHandle> activeHandles =
            Collections.synchronizedList(new ArrayList<>());

    ConnectionTestRunner(ClassLoader classLoader, int timeoutMillis, ProgressListener listener) {
        this(classLoader, timeoutMillis, listener, BATCH_PARALLELISM);
    }

    ConnectionTestRunner(
            ClassLoader classLoader,
            int timeoutMillis,
            ProgressListener listener,
            int parallelism) {
        this.classLoader = classLoader;
        this.timeoutMillis = Math.max(1, timeoutMillis);
        this.listener = listener != null ? listener : ProgressListener.NOOP;
        this.parallelism = AnalysisParallelism.normalize(parallelism);
    }

    List<CompletableFuture<Void>> workerCompletions() {
        synchronized (workerCompletions) {
            return new ArrayList<>(workerCompletions);
        }
    }

    List<Map<String, Object>> run(List<NodeTarget> targets) {
        List<List<Batch>> batchesPerNode = new ArrayList<>();
        List<Map<String, Object>> plan = new ArrayList<>();
        for (NodeTarget target : targets) {
            List<Batch> batches = splitBatches(target.config);
            batchesPerNode.add(batches);
            Map<String, Object> entry =
                    ConnectionProbeSupport.baseResult(target.node, target.config);
            entry.put("status", "pending");
            entry.put("tableTotal", countTables(batches));
            entry.put("tableChecked", 0);
            plan.add(entry);
        }
        listener.onPlan(plan);
        List<NodeWork> workItems = new ArrayList<>();
        for (int i = 0; i < targets.size(); i++) {
            workItems.add(new NodeWork(targets.get(i), batchesPerNode.get(i)));
        }
        int batchParallelism = targets.size() == 1 ? parallelism : 1;
        ProgressListener schedulingListener =
                new ProgressListener() {
                    @Override
                    public void onPlan(List<Map<String, Object>> nodes) {
                        listener.onPlan(nodes);
                    }

                    @Override
                    public void onProgress(Map<String, Object> node) {
                        listener.onProgress(node);
                    }

                    @Override
                    public void onNodeFinished(Map<String, Object> node) {
                        listener.onNodeFinished(node);
                    }
                };
        try {
            return CatalogTableBatchResolver.mapOrdered(
                    workItems,
                    classLoader,
                    schedulingListener,
                    work -> probeNode(work.target, work.batches, batchParallelism),
                    (index, check) -> {},
                    parallelism);
        } finally {
            synchronized (workerCompletions) {
                schedulingFinished = true;
            }
            cancelActiveProbes();
        }
    }

    void cancelActiveProbes() {
        synchronized (activeHandles) {
            for (ConnectionProbeSupport.ProbeHandle handle : activeHandles) {
                handle.cancel();
            }
        }
    }

    private Map<String, Object> probeNode(
            NodeTarget target, List<Batch> batches, int batchParallelism) {
        long started = System.nanoTime();
        int tableTotal = countTables(batches);
        List<Map<String, Object>> outcomes = new ArrayList<>();
        List<Batch> finished = new ArrayList<>();
        int checked = 0;
        boolean cancelled = false;
        for (int offset = 0; offset < batches.size(); offset += batchParallelism) {
            if (listener.isCancelled()) {
                cancelled = true;
                break;
            }
            List<Batch> window =
                    batches.subList(offset, Math.min(batches.size(), offset + batchParallelism));
            List<ConnectionProbeSupport.ProbeHandle> handles = new ArrayList<>();
            for (Batch batch : window) {
                synchronized (workerCompletions) {
                    if (schedulingFinished) throw new java.util.concurrent.CancellationException();
                    ConnectionProbeSupport.ProbeHandle handle =
                            ConnectionProbeSupport.startProbe(
                                    target.node,
                                    batch.config,
                                    target.loader == null ? classLoader : target.loader,
                                    timeoutMillis);
                    workerCompletions.add(handle.completion());
                    activeHandles.add(handle);
                    handles.add(handle);
                }
            }
            if (!awaitWindow(handles, listener)) {
                handles.forEach(ConnectionProbeSupport.ProbeHandle::cancel);
                activeHandles.removeAll(handles);
                cancelled = true;
                break;
            }
            for (int i = 0; i < handles.size(); i++) {
                ConnectionProbeSupport.ProbeHandle handle = handles.get(i);
                outcomes.add(handle.await());
                activeHandles.remove(handle);
                finished.add(window.get(i));
                checked += window.get(i).tables.size();
            }
            if (listener.isCancelled()) {
                cancelled = true;
                break;
            }
            if (tableTotal > 0) {
                Map<String, Object> progress =
                        ConnectionProbeSupport.baseResult(target.node, target.config);
                progress.put("status", "running");
                progress.put("tableTotal", tableTotal);
                progress.put("tableChecked", checked);
                listener.onProgress(progress);
            }
        }
        Map<String, Object> check = aggregate(target, finished, outcomes, tableTotal, cancelled);
        check.put("durationMs", TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - started));
        listener.onNodeFinished(check);
        return check;
    }

    private static boolean awaitWindow(
            List<ConnectionProbeSupport.ProbeHandle> handles, ProgressListener listener) {
        while (true) {
            if (listener.isCancelled()) {
                return false;
            }
            boolean settled = true;
            for (ConnectionProbeSupport.ProbeHandle handle : handles) {
                if (!handle.waitUntilSettled(CANCEL_POLL_MILLIS)) {
                    settled = false;
                }
            }
            if (Thread.currentThread().isInterrupted()) {
                return false;
            }
            if (settled) {
                return true;
            }
        }
    }

    private Map<String, Object> aggregate(
            NodeTarget target,
            List<Batch> batches,
            List<Map<String, Object>> outcomes,
            int tableTotal,
            boolean cancelled) {
        Map<String, Object> base = ConnectionProbeSupport.baseResult(target.node, target.config);
        List<String> failedTables = new ArrayList<>();
        List<String> timedOutTables = new ArrayList<>();
        Map<String, Object> firstFailure = null;
        Map<String, Object> firstTimeout = null;
        Map<String, Object> firstSuccess = null;
        Map<String, Object> firstOther = null;
        int verified = 0;
        for (int i = 0; i < outcomes.size(); i++) {
            Map<String, Object> outcome = outcomes.get(i);
            List<String> tables = batches.get(i).tables;
            String status = String.valueOf(outcome.get("status"));
            if ("success".equals(status)) {
                if (TABLE_VERIFYING_PROBE.equals(outcome.get("probeMethod"))) {
                    verified += tables.size();
                }
                if (firstSuccess == null) {
                    firstSuccess = outcome;
                }
            } else if ("failed".equals(status) && "timeout".equals(outcome.get("probeMethod"))) {
                timedOutTables.addAll(tables);
                if (firstTimeout == null) {
                    firstTimeout = outcome;
                }
            } else if ("failed".equals(status)) {
                failedTables.addAll(tables);
                if (firstFailure == null) {
                    firstFailure = outcome;
                }
            } else if (firstOther == null) {
                firstOther = outcome;
            }
        }
        Map<String, Object> result = new LinkedHashMap<>(base);
        if (cancelled) {
            result.put("status", STATUS_CANCELLED);
            result.put("message", "连接测试已取消。");
        } else if (outcomes.size() == 1) {
            result.putAll(outcomes.get(0));
        } else if (firstFailure != null) {
            result.putAll(firstFailure);
            result.put(
                    "message",
                    String.format(
                            "%d 张表校验失败 %s: %s",
                            failedTables.size(), failedTables, firstFailure.get("message")));
        } else if (firstTimeout != null && firstSuccess != null) {
            result.put("status", STATUS_INCOMPLETE);
            result.put("severity", "warning");
            result.put("probeMethod", firstSuccess.get("probeMethod"));
            result.put(
                    "message",
                    String.format(
                            "已连通，%d 张表在 %d ms 内未完成结构校验 %s，可能是网络较慢或元数据查询较慢。",
                            timedOutTables.size(), timeoutMillis, timedOutTables));
        } else if (firstTimeout != null) {
            result.putAll(firstTimeout);
        } else if (firstSuccess != null && firstOther == null) {
            result.putAll(firstSuccess);
            result.put("message", String.format("连接成功，已校验 %d 张表。", verified));
        } else if (firstOther != null) {
            result.putAll(firstOther);
        }
        result.put("tableTotal", tableTotal);
        result.put("tableVerified", verified);
        return result;
    }

    static List<Batch> splitBatches(Config config) {
        List<Batch> batches = new ArrayList<>();
        if (config == null || !config.hasPath(TABLE_LIST_KEY)) {
            batches.add(new Batch(config, singleTable(config)));
            return batches;
        }
        ConfigValue raw = config.getValue(TABLE_LIST_KEY);
        if (raw.valueType() != ConfigValueType.LIST) {
            batches.add(new Batch(config, Collections.emptyList()));
            return batches;
        }
        ConfigList tableList = (ConfigList) raw;
        if (tableList.size() <= TABLE_BATCH_SIZE) {
            batches.add(new Batch(config, tableLabels(tableList)));
            return batches;
        }
        for (int i = 0; i < tableList.size(); i += TABLE_BATCH_SIZE) {
            List<ConfigValue> slice =
                    new ArrayList<>(
                            tableList.subList(i, Math.min(tableList.size(), i + TABLE_BATCH_SIZE)));
            Config sub = config.withValue(TABLE_LIST_KEY, ConfigValueFactory.fromIterable(slice));
            batches.add(new Batch(sub, tableLabels(slice)));
        }
        return batches;
    }

    private static List<String> singleTable(Config config) {
        if (config != null && config.hasPath("table_path")) {
            return Collections.singletonList(config.getValue("table_path").unwrapped().toString());
        }
        return Collections.emptyList();
    }

    private static List<String> tableLabels(List<? extends ConfigValue> values) {
        List<String> labels = new ArrayList<>();
        for (int i = 0; i < values.size(); i++) {
            labels.add(tableLabel(values.get(i), i));
        }
        return labels;
    }

    private static String tableLabel(ConfigValue value, int index) {
        if (value instanceof ConfigObject) {
            ConfigObject object = (ConfigObject) value;
            for (String key : new String[] {"table_path", "query"}) {
                ConfigValue item = object.get(key);
                if (item != null && StringUtils.isNotBlank(String.valueOf(item.unwrapped()))) {
                    return abbreviate(String.valueOf(item.unwrapped()));
                }
            }
        }
        return "#" + (index + 1);
    }

    private static String abbreviate(String value) {
        return value.length() <= 80 ? value : value.substring(0, 77) + "...";
    }

    private static int countTables(List<Batch> batches) {
        int total = 0;
        for (Batch batch : batches) {
            total += batch.tables.size();
        }
        return total;
    }
}

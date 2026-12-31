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

import org.apache.seatunnel.api.configuration.ReadonlyConfig;
import org.apache.seatunnel.api.table.catalog.CatalogTable;

import io.github.leonyoah.stx.proxy.service.plugin.PluginClassLoaderUtils;
import io.github.leonyoah.stx.proxy.service.support.ProxyException;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.BiConsumer;
import java.util.function.BiFunction;
import java.util.function.Function;

final class CatalogTableBatchResolver {

    static final int CANCELLED_STATUS_CODE = 499;

    private static final AtomicInteger WORKER_SEQ = new AtomicInteger();

    private CatalogTableBatchResolver() {}

    static List<CatalogTable> resolve(
            Map<String, Object> nodeInfo,
            Config sourceConfig,
            ClassLoader classLoader,
            ProgressListener listener,
            BiFunction<ReadonlyConfig, ClassLoader, List<CatalogTable>> resolver) {
        return resolve(
                nodeInfo,
                sourceConfig,
                classLoader,
                listener,
                resolver,
                ConnectionTestRunner.BATCH_PARALLELISM);
    }

    static List<CatalogTable> resolve(
            Map<String, Object> nodeInfo,
            Config sourceConfig,
            ClassLoader classLoader,
            ProgressListener listener,
            BiFunction<ReadonlyConfig, ClassLoader, List<CatalogTable>> resolver,
            int parallelism) {
        List<CatalogTable> merged = new ArrayList<>();
        for (List<CatalogTable> tables :
                resolveBatches(
                        nodeInfo, sourceConfig, classLoader, listener, resolver, parallelism)) {
            merged.addAll(tables);
        }
        return merged;
    }

    static <T> List<T> resolveBatches(
            Map<String, Object> nodeInfo,
            Config sourceConfig,
            ClassLoader classLoader,
            ProgressListener listener,
            BiFunction<ReadonlyConfig, ClassLoader, T> resolver,
            int parallelism) {
        ProgressListener effectiveListener = listener != null ? listener : ProgressListener.NOOP;
        List<ConnectionTestRunner.Batch> batches = ConnectionTestRunner.splitBatches(sourceConfig);
        throwIfCancelled(effectiveListener);
        if (batches.size() <= 1) {
            return java.util.Collections.singletonList(
                    resolver.apply(ReadonlyConfig.fromConfig(sourceConfig), classLoader));
        }
        int tableTotal = 0;
        for (ConnectionTestRunner.Batch batch : batches) {
            tableTotal += batch.tables.size();
        }
        int total = tableTotal;
        int[] checked = {0};
        return mapOrdered(
                batches,
                classLoader,
                effectiveListener,
                batch -> resolver.apply(ReadonlyConfig.fromConfig(batch.config), classLoader),
                (index, tables) -> {
                    checked[0] += batches.get(index).tables.size();
                    Map<String, Object> progress = new LinkedHashMap<>(nodeInfo);
                    progress.put("status", "running");
                    progress.put("tableTotal", total);
                    progress.put("tableChecked", checked[0]);
                    effectiveListener.onProgress(progress);
                },
                parallelism);
    }

    static <T, R> List<R> mapOrdered(
            List<T> items,
            ClassLoader classLoader,
            ProgressListener listener,
            Function<T, R> task,
            BiConsumer<Integer, R> onCompleted) {
        return mapOrdered(
                items,
                classLoader,
                listener,
                task,
                onCompleted,
                ConnectionTestRunner.BATCH_PARALLELISM);
    }

    static <T, R> List<R> mapOrdered(
            List<T> items,
            ClassLoader classLoader,
            ProgressListener listener,
            Function<T, R> task,
            BiConsumer<Integer, R> onCompleted,
            int parallelism) {
        ProgressListener effectiveListener = listener != null ? listener : ProgressListener.NOOP;
        List<R> results = new ArrayList<>();
        if (items.size() <= 1) {
            for (int i = 0; i < items.size(); i++) {
                throwIfCancelled(effectiveListener);
                R result = task.apply(items.get(i));
                results.add(result);
                onCompleted.accept(i, result);
            }
            return results;
        }
        ExecutorService executor =
                Executors.newFixedThreadPool(
                        Math.min(AnalysisParallelism.normalize(parallelism), items.size()),
                        runnable -> {
                            Thread thread =
                                    new Thread(
                                            runnable,
                                            "stx-catalog-resolver-" + WORKER_SEQ.incrementAndGet());
                            thread.setDaemon(true);
                            return thread;
                        });
        List<Future<R>> futures = new ArrayList<>();
        try {
            for (T item : items) {
                futures.add(
                        executor.submit(
                                () -> {
                                    Thread thread = Thread.currentThread();
                                    ClassLoader previous = thread.getContextClassLoader();
                                    try (AutoCloseable lease =
                                            PluginClassLoaderUtils.retain(classLoader)) {
                                        thread.setContextClassLoader(classLoader);
                                        return task.apply(item);
                                    } finally {
                                        thread.setContextClassLoader(previous);
                                    }
                                }));
            }
            for (int i = 0; i < futures.size(); i++) {
                R result = awaitBatch(futures.get(i), effectiveListener);
                results.add(result);
                onCompleted.accept(i, result);
            }
            return results;
        } finally {
            for (Future<R> future : futures) {
                future.cancel(true);
            }
            executor.shutdownNow();
        }
    }

    static boolean isCancellation(Throwable error) {
        return error instanceof ProxyException
                && ((ProxyException) error).getStatusCode() == CANCELLED_STATUS_CODE;
    }

    static void throwIfCancelled(ProgressListener listener) {
        if (listener != null && listener.isCancelled()) {
            throw new ProxyException(CANCELLED_STATUS_CODE, "Analysis cancelled");
        }
    }

    private static <R> R awaitBatch(Future<R> future, ProgressListener listener) {
        while (true) {
            throwIfCancelled(listener);
            try {
                return future.get(ConnectionTestRunner.CANCEL_POLL_MILLIS, TimeUnit.MILLISECONDS);
            } catch (TimeoutException ignored) {
                if (Thread.currentThread().isInterrupted()) {
                    throw new ProxyException(CANCELLED_STATUS_CODE, "Analysis cancelled");
                }
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new ProxyException(CANCELLED_STATUS_CODE, "Analysis cancelled", e);
            } catch (ExecutionException e) {
                Throwable cause = e.getCause() != null ? e.getCause() : e;
                if (cause instanceof RuntimeException) {
                    throw (RuntimeException) cause;
                }
                throw new ProxyException(400, cause.getMessage(), cause);
            }
        }
    }
}

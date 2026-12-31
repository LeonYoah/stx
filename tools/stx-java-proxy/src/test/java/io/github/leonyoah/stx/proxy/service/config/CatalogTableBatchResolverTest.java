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
import org.apache.seatunnel.shade.com.typesafe.config.ConfigFactory;

import org.apache.seatunnel.api.table.factory.Factory;

import org.junit.jupiter.api.Test;

import io.github.leonyoah.stx.proxy.service.plugin.ConnectorScope;
import io.github.leonyoah.stx.proxy.service.support.ProxyException;

import java.net.URLClassLoader;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

class CatalogTableBatchResolverTest {

    private static Config source(int tables) {
        StringBuilder hocon = new StringBuilder("plugin_name = \"Jdbc\"\ntable_list = [\n");
        for (int i = 0; i < tables; i++) {
            hocon.append("  { table_path = \"demo.t").append(i).append("\" }\n");
        }
        return ConfigFactory.parseString(hocon.append("]\n").toString());
    }

    @Test
    void splitsTableListIntoBatchesAndReportsProgress() {
        List<Integer> batchSizes = new CopyOnWriteArrayList<>();
        List<Object> checked = new CopyOnWriteArrayList<>();
        ProgressListener listener =
                new ProgressListener() {
                    @Override
                    public void onProgress(Map<String, Object> progress) {
                        checked.add(progress.get("tableChecked"));
                    }
                };
        CatalogTableBatchResolver.resolve(
                Collections.singletonMap("nodeId", "source-0"),
                source(12),
                getClass().getClassLoader(),
                listener,
                (config, loader) -> {
                    batchSizes.add(config.toMap().containsKey("table_list") ? 1 : 0);
                    return Collections.emptyList();
                });
        assertEquals(3, batchSizes.size());
        assertEquals(Arrays.asList(5, 10, 12), checked);
    }

    @Test
    void smallTableListResolvesInCallerThread() {
        Thread caller = Thread.currentThread();
        AtomicBoolean sameThread = new AtomicBoolean();
        CatalogTableBatchResolver.resolve(
                Collections.emptyMap(),
                source(3),
                getClass().getClassLoader(),
                null,
                (config, loader) -> {
                    sameThread.set(Thread.currentThread() == caller);
                    return Collections.emptyList();
                });
        assertTrue(sameThread.get());
    }

    @Test
    void cancellationStopsPendingBatches() {
        AtomicBoolean cancelled = new AtomicBoolean();
        ProgressListener listener =
                new ProgressListener() {
                    @Override
                    public boolean isCancelled() {
                        return cancelled.get();
                    }
                };
        ProxyException error =
                assertThrows(
                        ProxyException.class,
                        () ->
                                CatalogTableBatchResolver.resolve(
                                        Collections.emptyMap(),
                                        source(20),
                                        getClass().getClassLoader(),
                                        listener,
                                        (config, loader) -> {
                                            cancelled.set(true);
                                            try {
                                                Thread.sleep(5000);
                                            } catch (InterruptedException e) {
                                                Thread.currentThread().interrupt();
                                            }
                                            return Collections.emptyList();
                                        }));
        assertTrue(CatalogTableBatchResolver.isCancellation(error));
    }

    @Test
    void cancelledBatchRetainsExplicitLoaderUntilWorkerExits() throws Exception {
        String jdbc =
                "target/it-plugins/connector-jdbc-"
                        + Factory.class.getPackage().getImplementationVersion()
                        + ".jar";
        AtomicBoolean cancelled = new AtomicBoolean();
        CompletableFuture<Void> resume = new CompletableFuture<>();
        CompletableFuture<Boolean> worker = new CompletableFuture<>();
        ProgressListener listener =
                new ProgressListener() {
                    @Override
                    public boolean isCancelled() {
                        return cancelled.get();
                    }
                };
        try (ConnectorScope scope =
                new ConnectorScope(
                        getClass().getClassLoader(),
                        "source",
                        "Jdbc",
                        Collections.singletonList(jdbc))) {
            URLClassLoader loader = (URLClassLoader) scope.classLoader();
            ProxyException error =
                    assertThrows(
                            ProxyException.class,
                            () ->
                                    CatalogTableBatchResolver.mapOrdered(
                                            Arrays.asList(1, 2),
                                            loader,
                                            listener,
                                            item -> {
                                                cancelled.set(true);
                                                resume.join();
                                                worker.complete(
                                                        Thread.currentThread()
                                                                                .getContextClassLoader()
                                                                        == loader
                                                                && loader.findResource(
                                                                                "META-INF/services/"
                                                                                        + Factory
                                                                                                .class
                                                                                                .getName())
                                                                        != null);
                                                return item;
                                            },
                                            (index, result) -> {},
                                            1));
            assertTrue(CatalogTableBatchResolver.isCancellation(error));
        } finally {
            resume.complete(null);
        }
        assertTrue(worker.get(5, TimeUnit.SECONDS));
    }

    @Test
    void mapOrderedKeepsInputOrderWhileRunningInParallel() {
        Set<String> threads = ConcurrentHashMap.newKeySet();
        List<Integer> completed = new CopyOnWriteArrayList<>();
        List<Integer> results =
                CatalogTableBatchResolver.mapOrdered(
                        Arrays.asList(1, 2, 3, 4, 5, 6),
                        getClass().getClassLoader(),
                        null,
                        value -> {
                            threads.add(Thread.currentThread().getName());
                            try {
                                Thread.sleep((7 - value) * 20L);
                            } catch (InterruptedException e) {
                                Thread.currentThread().interrupt();
                            }
                            return value * 10;
                        },
                        (index, value) -> completed.add(index));
        assertEquals(Arrays.asList(10, 20, 30, 40, 50, 60), results);
        assertEquals(Arrays.asList(0, 1, 2, 3, 4, 5), completed);
        assertTrue(threads.size() > 1);
    }

    @Test
    void mapOrderedHonorsConfiguredParallelism() {
        AtomicInteger active = new AtomicInteger();
        AtomicInteger maxActive = new AtomicInteger();
        CatalogTableBatchResolver.mapOrdered(
                Arrays.asList(1, 2, 3, 4, 5, 6),
                getClass().getClassLoader(),
                null,
                value -> {
                    int current = active.incrementAndGet();
                    maxActive.accumulateAndGet(current, Math::max);
                    try {
                        Thread.sleep(30);
                    } catch (InterruptedException e) {
                        Thread.currentThread().interrupt();
                    }
                    active.decrementAndGet();
                    return value;
                },
                (index, value) -> {},
                2);
        assertEquals(2, maxActive.get());
    }
}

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

import org.junit.jupiter.api.Test;

import io.github.leonyoah.stx.proxy.model.NodeKind;

import java.net.ServerSocket;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ConnectionTestRunnerTest {

    private static Config jdbcSource(int port, int tables) {
        StringBuilder hocon = new StringBuilder();
        hocon.append("plugin_name = \"Jdbc\"\n");
        hocon.append("url = \"jdbc:mysql://127.0.0.1:").append(port).append("/demo\"\n");
        hocon.append("driver = \"com.mysql.cj.jdbc.Driver\"\n");
        hocon.append("table_list = [\n");
        for (int i = 0; i < tables; i++) {
            hocon.append("  { table_path = \"demo.t").append(i).append("\" }\n");
        }
        hocon.append("]\n");
        return ConfigFactory.parseString(hocon.toString());
    }

    private static int closedPort() throws Exception {
        try (ServerSocket socket = new ServerSocket(0)) {
            return socket.getLocalPort();
        }
    }

    @Test
    void splitsTableListIntoBatchesOfFive() {
        List<ConnectionTestRunner.Batch> batches =
                ConnectionTestRunner.splitBatches(jdbcSource(3306, 12));
        assertEquals(3, batches.size());
        assertEquals(5, batches.get(0).config.getList("table_list").size());
        assertEquals(2, batches.get(2).config.getList("table_list").size());
        assertEquals("demo.t10", batches.get(2).tables.get(0));
        assertEquals("jdbc:mysql://127.0.0.1:3306/demo", batches.get(2).config.getString("url"));
    }

    @Test
    void keepsSmallTableListInOneBatch() {
        List<ConnectionTestRunner.Batch> batches =
                ConnectionTestRunner.splitBatches(jdbcSource(3306, 5));
        assertEquals(1, batches.size());
        assertEquals(5, batches.get(0).tables.size());
    }

    @Test
    void nodeWithoutTableListRunsOnce() {
        List<ConnectionTestRunner.Batch> batches =
                ConnectionTestRunner.splitBatches(
                        ConfigFactory.parseString("plugin_name = \"Kafka\"\n"));
        assertEquals(1, batches.size());
        assertTrue(batches.get(0).tables.isEmpty());
    }

    @Test
    void reportsPlanAndAggregatedFailureAcrossBatches() throws Exception {
        int port = closedPort();
        List<List<Map<String, Object>>> plans = new CopyOnWriteArrayList<>();
        List<Map<String, Object>> finished = new CopyOnWriteArrayList<>();
        ConnectionTestListener listener =
                new ConnectionTestListener() {
                    @Override
                    public void onPlan(List<Map<String, Object>> nodes) {
                        plans.add(nodes);
                    }

                    @Override
                    public void onNodeFinished(Map<String, Object> check) {
                        finished.add(check);
                    }
                };
        ConnectionTestRunner runner =
                new ConnectionTestRunner(getClass().getClassLoader(), 3500, listener);
        List<ConnectionTestRunner.NodeTarget> targets = new ArrayList<>();
        targets.add(
                new ConnectionTestRunner.NodeTarget(
                        ProbeTestSupport.node(NodeKind.SOURCE, "Jdbc"), jdbcSource(port, 12)));
        List<Map<String, Object>> checks = runner.run(targets);

        assertEquals(1, plans.size());
        assertEquals(12, plans.get(0).get(0).get("tableTotal"));
        assertEquals(1, finished.size());
        Map<String, Object> check = checks.get(0);
        assertEquals("failed", check.get("status"));
        assertEquals(12, check.get("tableTotal"));
        assertEquals(0, check.get("tableVerified"));
        assertTrue(String.valueOf(check.get("message")).contains("demo.t11"));
        assertTrue(check.containsKey("durationMs"));
    }

    @Test
    void stopsStartingBatchesAfterCancellation() throws Exception {
        int port = closedPort();
        ConnectionTestListener cancelled =
                new ConnectionTestListener() {
                    @Override
                    public boolean isCancelled() {
                        return true;
                    }
                };
        ConnectionTestRunner runner =
                new ConnectionTestRunner(getClass().getClassLoader(), 3500, cancelled);
        List<Map<String, Object>> checks =
                runner.run(
                        Collections.singletonList(
                                new ConnectionTestRunner.NodeTarget(
                                        ProbeTestSupport.node(NodeKind.SOURCE, "Jdbc"),
                                        jdbcSource(port, 12))));
        assertEquals(ConnectionTestRunner.STATUS_CANCELLED, checks.get(0).get("status"));
        assertTrue(runner.workerCompletions().isEmpty());
    }
}

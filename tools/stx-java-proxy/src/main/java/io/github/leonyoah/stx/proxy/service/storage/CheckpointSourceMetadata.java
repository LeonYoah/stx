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

import org.apache.seatunnel.api.table.catalog.TablePath;

import io.github.leonyoah.stx.proxy.service.support.SourceMetadata;

import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collection;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;

import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.fields;
import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.missing;
import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.schema;
import static io.github.leonyoah.stx.proxy.service.support.SourceMetadata.text;

final class CheckpointSourceMetadata {
    private static final String SNAPSHOT =
            "org.apache.seatunnel.connectors.cdc.base.source.split.SnapshotSplit";
    private static final String SNAPSHOT_STATE =
            "org.apache.seatunnel.connectors.cdc.base.source.enumerator.state.SnapshotPhaseState";
    private static final String INCREMENTAL_STATE =
            "org.apache.seatunnel.connectors.cdc.base.source.enumerator.state.IncrementalPhaseState";
    private static final String TABLE_ID = "io.debezium.relational.TableId";
    private final SourceMetadata assigned = new SourceMetadata("assigned");
    private final SourceMetadata snapshot = new SourceMetadata("snapshotTracked");
    private final SourceMetadata pending = new SourceMetadata("pending");
    private final SourceMetadata tracked = new SourceMetadata("tracked");
    private final CheckpointSourceActionMatcher.SourceTarget target;
    private final StreamingSourceDescriptorRegistry.StreamingSourceDescriptor descriptor;
    private final String projector;
    private final Set<String> splitIds = new HashSet<>();
    private boolean snapshotComplete;
    private boolean snapshotActive;
    private int budget = 8192;
    private Object converter;
    private Object serializer;

    CheckpointSourceMetadata(
            CheckpointSourceActionMatcher.SourceTarget target,
            StreamingSourceDescriptorRegistry.StreamingSourceDescriptor descriptor) {
        this.target = target;
        this.descriptor = descriptor;
        this.projector = descriptor.getProjectorId();
    }

    Map<String, Object> extract(
            Object action, Object coordinator, List<List<Object>> splits, Object checkpoint) {
        boolean completeAssignment = false;
        try {
            coordinator(coordinator);
            for (int i = 0; i < splits.size(); i++) {
                for (Object part : splits.get(i)) {
                    checkBudget();
                    split(part, i, assigned);
                }
            }
            completeAssignment =
                    "cdc-projector".equals(projector)
                            && !snapshotActive
                            && completeIncrementalSplits(
                                    action,
                                    splits,
                                    splitIds,
                                    target.incrementalParallelism(),
                                    incrementalPhase(coordinator));
        } catch (RuntimeException | LinkageError ignored) {
            for (SourceMetadata group : Arrays.asList(assigned, snapshot, pending, tracked)) {
                if (!group.empty() || group == assigned)
                    group.partial(budget < 0 ? "budget" : "decode_failed");
            }
        } finally {
            get(converter, "close");
        }
        List<Map<String, Object>> groups = new ArrayList<>();
        if (!assigned.empty() && snapshotActive) assigned.partial("mixed_phase");
        if (assigned.empty() && snapshot.empty() && pending.empty() && tracked.empty())
            assigned.partial("missing_state");
        for (SourceMetadata group : Arrays.asList(assigned, snapshot, pending, tracked)) {
            if (group.empty()) continue;
            boolean complete =
                    group == snapshot && snapshotComplete
                            || group == assigned && completeAssignment;
            Map<String, Object> data =
                    group.result(
                            target.getConfigIndex(),
                            target.getPluginName(),
                            "checkpoint",
                            complete);
            Object time = get(checkpoint, "getCompletedTimestamp");
            if (time instanceof Number)
                data.put(
                        "completedAt",
                        Instant.ofEpochMilli(((Number) time).longValue()).toString());
            data.put("checkpointId", decimal(get(checkpoint, "getCheckpointId")));
            data.put("pipelineId", get(checkpoint, "getPipelineId"));
            data.put("engineJobId", decimal(get(checkpoint, "getJobId")));
            groups.add(data);
        }

        Map<String, Object> result = groups.remove(0);
        if (!groups.isEmpty()) result.put("relatedScopes", groups);
        return result;
    }

    private boolean incrementalPhase(Object coordinator) {
        if (matches(coordinator, INCREMENTAL_STATE)) return true;
        Object phase = get(coordinator, "getSnapshotPhaseState");
        return matches(coordinator, descriptor.getEnumeratorStateClassName())
                && matches(phase, SNAPSHOT_STATE)
                && Boolean.TRUE.equals(get(phase, "isAssignerCompleted"))
                && matches(get(coordinator, "getIncrementalPhaseState"), INCREMENTAL_STATE);
    }

    static boolean completeIncrementalSplits(
            Object action,
            List<List<Object>> splits,
            Set<String> ids,
            int expected,
            boolean incrementalPhase) {
        Collection<?> subtasks = collection(get(action, "getSubtaskStates"));
        if (ids.isEmpty()
                || splits.size() != subtasks.size()
                || !Integer.valueOf(splits.size()).equals(get(action, "getParallelism")))
            return false;
        Object key = get(action, "getStateKey");
        boolean idle = false;
        int i = 0;
        int decoded = 0;
        for (Object subtask : subtasks) {
            List<Object> parts = splits.get(i);
            if (subtask == null && parts.isEmpty()) {
                idle = true;
            } else if (!validState(subtask, key, i, parts.size())) {
                return false;
            }
            decoded += parts.size();
            i++;
        }
        if (decoded != ids.size() || (expected > 0 && expected != decoded)) return false;
        for (int index = 0; index < decoded; index++) {
            if (!ids.contains("incremental-split-" + index)) return false;
        }
        return !idle
                || (expected > 0
                        && incrementalPhase
                        && validState(get(action, "getCoordinatorState"), key, -1, 1));
    }

    private static boolean validState(Object state, Object key, int index, int decoded) {
        if (decoded <= 0
                || key == null
                || !key.equals(get(state, "getStateKey"))
                || !Integer.valueOf(index).equals(get(state, "getIndex"))) return false;
        Collection<?> chunks = collection(get(state, "getState"));
        return chunks.size() == decoded
                && chunks.stream()
                        .allMatch(chunk -> chunk instanceof byte[] && ((byte[]) chunk).length > 0);
    }

    private void checkBudget() {
        if (--budget < 0 || Thread.currentThread().isInterrupted())
            throw new IllegalStateException();
    }

    private void coordinator(Object state) {
        if (!matches(state, descriptor.getEnumeratorStateClassName())
                && !matches(state, SNAPSHOT_STATE)) return;
        switch (projector) {
            case "cdc-projector":
                Object phase =
                        matches(state, SNAPSHOT_STATE)
                                ? state
                                : get(state, "getSnapshotPhaseState");
                if (!matches(phase, SNAPSHOT_STATE)) return;
                snapshotActive = !Boolean.TRUE.equals(get(phase, "isAssignerCompleted"));
                Object processed = get(phase, "getAlreadyProcessedTables");
                Object remaining = get(phase, "getRemainingTables");
                snapshotComplete =
                        Boolean.TRUE.equals(get(phase, "isRemainingTablesCheckpointed"))
                                && processed instanceof Collection
                                && remaining instanceof Collection;
                for (Object tables : Arrays.asList(processed, remaining)) {
                    for (Object id : collection(tables)) cdcTable(snapshot, id, null);
                }
                for (Object item : collection(get(phase, "getRemainingSplits")))
                    split(item, -1, snapshot);
                for (Object item : map(get(phase, "getAssignedSplits")).values())
                    split(item, -1, snapshot);
                break;
            case "rocketmq-projector":
                for (Object item : collection(get(state, "getAssignSplits")))
                    split(item, -1, assigned);
                break;
            case "kafka-projector":
                for (Object item : collection(get(state, "getAssignedSplit")))
                    split(item, -1, assigned);
                break;
            case "tidb-projector":
            case "tablestore-projector":
            case "jdbc-projector":
            case "iceberg-projector":
                for (Object path : collection(get(state, "getPendingTables")))
                    tablePath(pending, path);
                String getter =
                        "tidb-projector".equals(projector) ? "getPendingSplit" : "getPendingSplits";
                for (Map.Entry<?, ?> entry : map(get(state, getter)).entrySet()) {
                    int subtask = entry.getKey() instanceof Integer ? (Integer) entry.getKey() : -1;
                    for (Object item : collection(entry.getValue())) split(item, subtask, pending);
                }
                for (Map.Entry<?, ?> entry : map(get(state, "getTableOffsets")).entrySet()) {
                    String name = tablePath(tracked, entry.getKey());
                    tracked.position(
                            fields(
                                    "object",
                                    name,
                                    "snapshotId",
                                    decimal(get(entry.getValue(), "getSnapshotId")),
                                    "timestampMs",
                                    decimal(get(entry.getValue(), "getSnapshotTimestampMs"))));
                }
                break;
            case "paimon-projector":
                for (Object item : collection(get(state, "getAssignedSplits")))
                    split(item, -1, assigned);
                for (Map.Entry<?, ?> entry : map(get(state, "getCurrentSnapshotIds")).entrySet()) {
                    checkBudget();
                    String name = text(entry.getKey());
                    tracked.add("table", null, null, null, name, name, missing("missing_schema"));
                    tracked.position(
                            fields("object", name, "snapshotId", decimal(entry.getValue())));
                }
                if (tracked.empty() && get(state, "getCurrentSnapshotId") != null)
                    tracked.position(
                            fields("snapshotId", decimal(get(state, "getCurrentSnapshotId"))));
                break;
            default:
                assigned.partial("unsupported");
        }
    }

    private void split(Object split, int index, SourceMetadata group) {
        checkBudget();
        if ("cdc-projector".equals(projector) && matches(split, SNAPSHOT)) {
            if (index >= 0) snapshotActive = true;
            Object id = get(split, "getTableId");
            cdcTable(snapshot, id, null);
            snapshot.position(
                    fields(
                            "subtask",
                            index,
                            "splitId",
                            text(get(split, "splitId")),
                            "object",
                            text(get(id, "identifier"))));
            return;
        }
        if (!matches(split, descriptor.getSplitClassName())) {
            group.partial("unsupported");
            return;
        }
        Map<String, Object> pos = fields("subtask", index < 0 ? null : index);
        switch (projector) {
            case "cdc-projector":
                String id = text(get(split, "splitId"));
                if (id == null || !splitIds.add(id)) group.partial("ambiguous_split");
                pos.put("splitId", id);
                Map<?, ?> history = map(get(split, "getHistoryTableChanges"));
                Collection<?> ids = collection(get(split, "getTableIds"));
                if (ids.isEmpty()) group.partial("missing_state");
                List<String> names = new ArrayList<>();
                for (Object table : ids) {
                    cdcTable(group, table, history.get(table));
                    names.add(text(get(table, "identifier")));
                }
                pos.put("objects", names);
                pos.put("offset", offset(get(split, "getStartupOffset")));
                break;
            case "tidb-projector":
                String db = text(get(split, "getDatabase"));
                String name = text(get(split, "getTable"));
                String fullName = db == null || name == null ? null : db + "." + name;
                group.add("table", null, db, null, name, fullName, missing("missing_schema"));
                pos.put("object", text(fullName));
                pos.put("offset", fields("resolvedTs", decimal(get(split, "getResolvedTs"))));
                break;
            case "tablestore-projector":
                String store = text(get(split, "getTableName"));
                group.add("table", null, null, null, store, store, missing("missing_schema"));
                pos.put("object", store);
                pos.put("splitId", decimal(get(split, "getSplitId")));
                break;
            case "rocketmq-projector":
                Object queue = get(split, "getMessageQueue");
                String mqTopic = text(get(queue, "getTopic"));
                group.add("topic", null, null, null, mqTopic, mqTopic, missing("missing_schema"));
                pos.put("object", mqTopic);
                pos.put("offset", fields("queueId", decimal(get(queue, "getQueueId"))));
                pos.put("startOffset", decimal(get(split, "getStartOffset")));
                pos.put("endOffset", decimal(get(split, "getEndOffset")));
                break;
            case "kafka-projector":
                Object partition = get(split, "getTopicPartition");
                String topic = text(get(partition, "topic"));
                group.add("topic", null, null, null, topic, topic, missing("missing_schema"));
                pos.put("object", topic);
                pos.put("partition", get(partition, "partition"));
                pos.put("startOffset", decimal(get(split, "getStartOffset")));
                pos.put("endOffset", decimal(get(split, "getEndOffset")));
                break;
            case "paimon-projector":
                String table = text(get(split, "getTableId"));
                group.add("table", null, null, null, table, table, missing("missing_schema"));
                pos.put("object", table);
                pos.put("splitId", text(get(split, "getId")));
                break;
            case "jdbc-projector":
            case "iceberg-projector":
                pos.put("object", tablePath(group, get(split, "getTablePath")));
                if ("jdbc-projector".equals(projector))
                    pos.put("splitId", text(get(split, "splitId")));
                pos.put("recordOffset", decimal(get(split, "getRecordOffset")));
                break;
            default:
                group.partial("unsupported");
                return;
        }
        group.position(pos);
    }

    private String tablePath(SourceMetadata group, Object value) {
        checkBudget();
        if (!(value instanceof TablePath) || TablePath.DEFAULT.equals(value)) {
            group.partial("invalid_identity");
            return null;
        }
        TablePath path = (TablePath) value;
        group.add(
                "table",
                null,
                path.getDatabaseName(),
                path.getSchemaName(),
                path.getTableName(),
                path.getFullName(),
                missing("missing_schema"));
        return text(path.getFullName());
    }

    private void cdcTable(SourceMetadata group, Object id, Object raw) {
        checkBudget();
        if (!matches(id, TABLE_ID)) {
            group.partial("invalid_identity");
            return;
        }
        Map<String, Object> schema = missing("missing_schema");
        if (raw instanceof byte[]) {
            try {
                schema = history(id, (byte[]) raw);
            } catch (ReflectiveOperationException | RuntimeException | LinkageError ignored) {
                schema = missing("decode_failed");
            }
        }
        group.add(
                "table",
                null,
                (String) get(id, "catalog"),
                (String) get(id, "schema"),
                (String) get(id, "table"),
                (String) get(id, "identifier"),
                schema);
    }

    private Map<String, Object> history(Object id, byte[] raw) throws ReflectiveOperationException {
        if (raw.length > 1024 * 1024) return missing("budget");
        ClassLoader loader = id.getClass().getClassLoader();
        if (converter == null) {
            Class<?> type =
                    Class.forName("org.apache.kafka.connect.json.JsonConverter", true, loader);
            converter = type.getConstructor().newInstance();
            type.getMethod("configure", Map.class, boolean.class)
                    .invoke(converter, Collections.singletonMap("schemas.enable", true), false);
            serializer =
                    Class.forName(
                                    "org.apache.seatunnel.connectors.cdc.debezium.ConnectTableChangeSerializer",
                                    true,
                                    loader)
                            .getConstructor()
                            .newInstance();
        }
        Object converted =
                converter
                        .getClass()
                        .getMethod("toConnectData", String.class, byte[].class)
                        .invoke(converter, "topic", raw);
        Object changeSet =
                serializer
                        .getClass()
                        .getMethod("deserialize", List.class, boolean.class)
                        .invoke(
                                serializer,
                                Collections.singletonList(get(converted, "value")),
                                false);
        Iterator<?> changes = ((Iterable<?>) changeSet).iterator();
        Object change = changes.next();
        Object table = get(change, "getTable");
        Class<?> tableType = Class.forName("io.debezium.relational.Table", false, loader);
        Object actual = tableType.getMethod("id").invoke(table);
        if (changes.hasNext() || "DROP".equals(String.valueOf(get(change, "getType"))))
            return missing("invalid_identity");
        for (String segment : Arrays.asList("catalog", "schema", "table")) {
            if (!java.util.Objects.equals(get(id, segment), get(actual, segment)))
                return missing("invalid_identity");
        }
        List<Map<String, Object>> columns = new ArrayList<>();
        Class<?> type = Class.forName("io.debezium.relational.Column", false, loader);
        for (Object column : collection(tableType.getMethod("columns").invoke(table))) {
            checkBudget();
            int length = (int) type.getMethod("length").invoke(column);
            String nativeType = text(type.getMethod("typeName").invoke(column));
            Object scale = type.getMethod("scale").invoke(column);
            columns.add(
                    fields(
                            "name",
                            text(type.getMethod("name").invoke(column)),
                            "position",
                            type.getMethod("position").invoke(column),
                            "nullable",
                            type.getMethod("isOptional").invoke(column),
                            "nativeType",
                            nativeType,
                            "length",
                            length < 0 ? null : length,
                            "precision",
                            length > 0
                                            && nativeType != null
                                            && nativeType.matches("(?i)DECIMAL|NUMBER|NUMERIC")
                                    ? length
                                    : null,
                            "scale",
                            scale instanceof Optional
                                    ? ((Optional<?>) scale).orElse(null)
                                    : scale));
        }
        return schema(
                columns,
                (Collection<?>) tableType.getMethod("primaryKeyColumnNames").invoke(table),
                "connector");
    }

    private static Map<String, String> offset(Object offset) {
        Map<?, ?> values = map(get(offset, "getOffset"));
        Map<String, String> result = new LinkedHashMap<>();
        for (String key :
                Arrays.asList(
                        "file",
                        "pos",
                        "row",
                        "event",
                        "scn",
                        "commit_scn",
                        "lsn",
                        "ts_sec",
                        "change_lsn",
                        "commit_lsn")) {
            Object value = values.get(key);
            if ((value instanceof Number || value instanceof String)
                    && String.valueOf(value).matches("[a-zA-Z0-9_.:-]{1,128}"))
                result.put(key, String.valueOf(value));
        }
        return result;
    }

    private static String decimal(Object value) {
        return value instanceof Number ? String.valueOf(value) : null;
    }

    private static boolean matches(Object value, String name) {
        return value != null && value.getClass().getName().equals(name);
    }

    private static Collection<?> collection(Object value) {
        return value instanceof Collection ? (Collection<?>) value : Collections.emptyList();
    }

    private static Map<?, ?> map(Object value) {
        return value instanceof Map ? (Map<?, ?>) value : Collections.emptyMap();
    }

    static Object get(Object value, String method) {
        if (value == null) return null;
        try {
            return value.getClass().getMethod(method).invoke(value);
        } catch (ReflectiveOperationException | RuntimeException | LinkageError ignored) {
            return null;
        }
    }
}

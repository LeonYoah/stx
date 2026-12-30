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

import org.junit.jupiter.api.Test;

import io.github.leonyoah.stx.proxy.service.support.SourceMetadata;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static io.github.leonyoah.stx.proxy.service.storage.CheckpointSourceMetadata.completeIncrementalSplits;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class CheckpointSourceMetadataTest {
    public static class Chunk {
        private final int index;

        Chunk(int index) {
            this.index = index;
        }

        public Chunk getTopicPartition() {
            return this;
        }

        public String topic() {
            return "topic." + index;
        }

        public int partition() {
            return index;
        }

        public long getStartOffset() {
            return 9007199254740993L;
        }

        public List<Chunk> getSubtaskStates() {
            return Arrays.asList(new Chunk(0), new Chunk(1));
        }

        public int getIndex() {
            return index;
        }

        public int getParallelism() {
            return 2;
        }

        public String getName() {
            return "ActionStateKey - pipeline-2 [Source[" + index + "]-Kafka]";
        }

        public Chunk getStateKey() {
            return this;
        }
    }

    @Test
    void usesUnabridgedDecodedSplitsAndNeverTreatsTopicAsTable() {
        List<Object> first = new ArrayList<>();
        for (int i = 0; i < 21; i++) first.add(new Chunk(i));
        StreamingSourceDescriptorRegistry.StreamingSourceDescriptor kafka =
                new StreamingSourceDescriptorRegistry.StreamingSourceDescriptor(
                        "Kafka",
                        StreamingSourceDescriptorRegistry.DecodeStrategy.DEFAULT_SERIALIZER_TYPED,
                        Chunk.class.getName(),
                        "KafkaSourceState",
                        null,
                        "kafka-projector");
        CheckpointSourceMetadata reader =
                new CheckpointSourceMetadata(
                        new CheckpointSourceActionMatcher.SourceTarget(
                                0, "Kafka", "Source[0]-Kafka"),
                        kafka);
        Map<String, Object> result =
                reader.extract(
                        new Chunk(0),
                        null,
                        Arrays.asList(first, Collections.singletonList(new Chunk(21))),
                        null);
        assertEquals(22, result.get("knownCount"));
        assertNull(result.get("totalCount"));
        assertEquals("topic", ((Map<?, ?>) ((List<?>) result.get("objects")).get(20)).get("kind"));
        assertEquals(
                "9007199254740993",
                ((Map<?, ?>) ((List<?>) result.get("positions")).get(21)).get("startOffset"));
    }

    @Test
    void rejectsAmbiguousActionAndWrongPipeline() {
        CheckpointSourceStateInspectService service = new CheckpointSourceStateInspectService();
        Map<Chunk, Chunk> states = new LinkedHashMap<>();
        states.put(new Chunk(0), new Chunk(0));
        states.put(new Chunk(1), new Chunk(1));
        assertNotNull(service.findSourceAction(states, "Source[0]-Kafka", 2));
        assertNull(service.findSourceAction(states, "Source[0]-Kafka", 1));
        assertNull(service.findSourceAction(states, "Source[0]-Kaf", 2));
        states.put(new Chunk(0), new Chunk(0));
        assertNull(service.findSourceAction(states, "Source[0]-Kafka", 2));
    }

    @Test
    void preservesSegmentsAndConflicts() {
        SourceMetadata data = new SourceMetadata("assigned");
        data.add(
                "table",
                null,
                "db",
                "a.b",
                "c",
                "db.a.b.c",
                SourceMetadata.missing("missing_schema"));
        data.add(
                "table",
                null,
                "db",
                "a",
                "b.c",
                "db.a.b.c",
                SourceMetadata.missing("missing_schema"));
        data.add(
                "table",
                null,
                "db",
                "a",
                "b.c",
                "db.a.b.c",
                SourceMetadata.missing("decode_failed"));
        data.add(
                "table",
                null,
                "db",
                null,
                "s",
                "jdbc:mysql://secret",
                SourceMetadata.missing("missing_schema"));
        Map<String, Object> result = data.result(0, "MySQL-CDC", "checkpoint", true);
        assertEquals(2, result.get("knownCount"));
        assertNull(result.get("totalCount"));
        Map<?, ?> obj = (Map<?, ?>) ((List<?>) result.get("objects")).get(1);
        assertEquals("schema_conflict", ((Map<?, ?>) obj.get("schema")).get("reason"));
        assertFalse(result.toString().contains("secret"));
    }

    public static class ReaderState {
        final int index;
        String key = "Source[0]-MySQL-CDC";
        List<byte[]> chunks = Collections.singletonList(new byte[] {1});
        List<ReaderState> readers;
        ReaderState coordinator;

        ReaderState(int index) {
            this.index = index;
        }

        public int getIndex() {
            return index;
        }

        public String getStateKey() {
            return key;
        }

        public List<byte[]> getState() {
            return chunks;
        }

        public int getParallelism() {
            return readers.size();
        }

        public List<ReaderState> getSubtaskStates() {
            return readers;
        }

        public ReaderState getCoordinatorState() {
            return coordinator;
        }
    }

    @Test
    void distinguishesIdleReaderFromLostOrCorruptIncrementalState() {
        ReaderState action = new ReaderState(-1);
        action.coordinator = new ReaderState(-1);
        ReaderState first = new ReaderState(0);
        action.readers = Arrays.asList(first, null);
        List<List<Object>> parts =
                Arrays.asList(Collections.singletonList(new Object()), Collections.emptyList());
        String id = "incremental-split-0";
        assertTrue(completeIncrementalSplits(action, parts, Collections.singleton(id), 1, true));
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 0, true));
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 2, true));
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 1, false));
        assertFalse(
                completeIncrementalSplits(
                        action, parts, Collections.singleton("incremental-split-1"), 1, true));
        assertFalse(
                completeIncrementalSplits(
                        action, parts.subList(0, 1), Collections.singleton(id), 1, true));
        action.readers.set(1, new ReaderState(1));
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 1, true));
        action.readers.set(1, null);
        first.chunks = Arrays.asList(new byte[] {1}, null);
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 1, true));
        first.chunks = Collections.singletonList(new byte[] {1});
        first.key = "Source[1]-MySQL-CDC";
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 1, true));
        first.key = action.key;
        action.coordinator = null;
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 1, true));
    }

    @Test
    void requiresEveryIncrementalBucketExactlyOnceEvenWithIdleReaders() {
        ReaderState action = new ReaderState(-1);
        action.coordinator = new ReaderState(-1);
        action.readers = Arrays.asList(new ReaderState(0), null, new ReaderState(2));
        List<Object> one = Collections.singletonList(new Object());
        List<List<Object>> parts = Arrays.asList(one, Collections.emptyList(), one);
        String id = "incremental-split-0";
        HashSet<String> ids = new HashSet<>(Arrays.asList(id, "incremental-split-1"));
        assertTrue(completeIncrementalSplits(action, parts, ids, 2, true));
        assertFalse(completeIncrementalSplits(action, parts, ids, 3, true));
        assertFalse(completeIncrementalSplits(action, parts, Collections.singleton(id), 1, true));
        assertFalse(
                completeIncrementalSplits(
                        action,
                        parts,
                        new HashSet<>(Arrays.asList(id, "incremental-split-2")),
                        2,
                        true));
        action.readers = Arrays.asList(new ReaderState(0), new ReaderState(1));
        assertTrue(completeIncrementalSplits(action, Arrays.asList(one, one), ids, 0, true));
        assertFalse(completeIncrementalSplits(action, Arrays.asList(one, one), ids, 3, true));
    }
}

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

import org.junit.jupiter.api.Test;

import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;

class AnalysisParallelismTest {

    @Test
    void defaultsToFourWhenMissingOrInvalid() {
        assertEquals(4, AnalysisParallelism.fromRequest(null));
        assertEquals(4, AnalysisParallelism.fromRequest(Collections.emptyMap()));
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("analysisParallelism", "bad");
        assertEquals(4, AnalysisParallelism.fromRequest(request));
    }

    @Test
    void clampsConfiguredValue() {
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("analysisParallelism", 0);
        assertEquals(1, AnalysisParallelism.fromRequest(request));
        request.put("analysisParallelism", 99);
        assertEquals(16, AnalysisParallelism.fromRequest(request));
        request.put("analysisParallelism", "8");
        assertEquals(8, AnalysisParallelism.fromRequest(request));
    }
}

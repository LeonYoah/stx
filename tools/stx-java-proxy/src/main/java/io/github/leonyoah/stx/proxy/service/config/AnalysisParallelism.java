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

import java.util.Map;

final class AnalysisParallelism {

    static final int DEFAULT = 4;
    static final int MIN = 1;
    static final int MAX = 16;

    private AnalysisParallelism() {}

    static int fromRequest(Map<String, Object> request) {
        if (request == null) {
            return DEFAULT;
        }
        Object raw = request.get("analysisParallelism");
        if (raw instanceof Number) {
            return normalize(((Number) raw).intValue());
        }
        if (raw instanceof String) {
            try {
                return normalize(Integer.parseInt(((String) raw).trim()));
            } catch (NumberFormatException ignored) {
                return DEFAULT;
            }
        }
        return DEFAULT;
    }

    static int normalize(int value) {
        return Math.max(MIN, Math.min(MAX, value));
    }
}

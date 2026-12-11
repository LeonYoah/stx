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

package io.github.leonyoah.stx.preview;

import org.apache.seatunnel.api.configuration.Option;
import org.apache.seatunnel.api.configuration.Options;

import java.util.Collections;
import java.util.Map;

public final class StxPreviewOptions {

    public static final String PLUGIN_NAME = "StxPreview";

    public static final Option<String> URL =
            Options.key("url")
                    .stringType()
                    .noDefaultValue()
                    .withDescription("STX preview collect callback URL");

    public static final Option<Map<String, String>> HEADERS =
            Options.key("headers")
                    .mapType()
                    .defaultValue(Collections.<String, String>emptyMap())
                    .withDescription("HTTP headers sent with preview callbacks");

    public static final Option<Integer> ROW_LIMIT =
            Options.key("row_limit")
                    .intType()
                    .defaultValue(100)
                    .withDescription("Maximum rows collected per writer before short-circuiting");

    public static final Option<Integer> BATCH_SIZE =
            Options.key("batch_size")
                    .intType()
                    .defaultValue(20)
                    .withDescription("Number of row events buffered per HTTP callback batch");

    public static final Option<Long> FLUSH_INTERVAL_MS =
            Options.key("flush_interval_ms")
                    .longType()
                    .defaultValue(500L)
                    .withDescription("Maximum buffer dwell time in milliseconds before flushing");

    public static final Option<Integer> CONNECT_TIMEOUT_MS =
            Options.key("connect_timeout_ms")
                    .intType()
                    .defaultValue(10000)
                    .withDescription("HTTP connect timeout in milliseconds");

    public static final Option<Integer> READ_TIMEOUT_MS =
            Options.key("read_timeout_ms")
                    .intType()
                    .defaultValue(15000)
                    .withDescription("HTTP read timeout in milliseconds");

    private StxPreviewOptions() {}
}

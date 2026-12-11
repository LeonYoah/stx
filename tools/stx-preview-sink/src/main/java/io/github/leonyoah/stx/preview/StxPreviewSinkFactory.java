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

import org.apache.seatunnel.api.configuration.util.OptionRule;
import org.apache.seatunnel.api.sink.SeaTunnelSink;
import org.apache.seatunnel.api.table.connector.TableSink;
import org.apache.seatunnel.api.table.factory.TableSinkFactory;
import org.apache.seatunnel.api.table.factory.TableSinkFactoryContext;
import org.apache.seatunnel.api.table.type.SeaTunnelRow;

import java.util.Arrays;
import java.util.List;

public class StxPreviewSinkFactory implements TableSinkFactory<SeaTunnelRow, Void, Void, Void> {

    @Override
    public String factoryIdentifier() {
        return StxPreviewOptions.PLUGIN_NAME;
    }

    @Override
    public OptionRule optionRule() {
        return OptionRule.builder()
                .required(StxPreviewOptions.URL)
                .optional(
                        StxPreviewOptions.HEADERS,
                        StxPreviewOptions.ROW_LIMIT,
                        StxPreviewOptions.BATCH_SIZE,
                        StxPreviewOptions.FLUSH_INTERVAL_MS,
                        StxPreviewOptions.CONNECT_TIMEOUT_MS,
                        StxPreviewOptions.READ_TIMEOUT_MS)
                .build();
    }

    @Override
    public List<String> excludeTablePlaceholderReplaceKeys() {
        return Arrays.asList(StxPreviewOptions.URL.key(), StxPreviewOptions.HEADERS.key());
    }

    @Override
    public TableSink<SeaTunnelRow, Void, Void, Void> createSink(TableSinkFactoryContext context) {
        return new TableSink<SeaTunnelRow, Void, Void, Void>() {
            @Override
            public SeaTunnelSink<SeaTunnelRow, Void, Void, Void> createSink() {
                return new StxPreviewSink(context.getOptions(), context.getCatalogTable());
            }
        };
    }
}

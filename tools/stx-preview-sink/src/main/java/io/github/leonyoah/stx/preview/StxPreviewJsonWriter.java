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

import org.apache.seatunnel.api.table.type.SeaTunnelRow;

import java.lang.reflect.Array;
import java.math.BigDecimal;
import java.time.Instant;
import java.time.temporal.TemporalAccessor;
import java.util.Base64;
import java.util.Collection;
import java.util.Date;
import java.util.Map;

final class StxPreviewJsonWriter {

    private StxPreviewJsonWriter() {}

    static String toJson(Object value) {
        StringBuilder sb = new StringBuilder(256);
        appendValue(sb, value);
        return sb.toString();
    }

    static void appendValue(StringBuilder sb, Object value) {
        if (value == null) {
            sb.append("null");
            return;
        }
        if (value instanceof Boolean) {
            sb.append(((Boolean) value).booleanValue() ? "true" : "false");
            return;
        }
        if (value instanceof BigDecimal) {
            sb.append(((BigDecimal) value).toPlainString());
            return;
        }
        if (value instanceof Double) {
            Double d = (Double) value;
            if (d.isNaN() || d.isInfinite()) {
                sb.append("null");
            } else {
                sb.append(d);
            }
            return;
        }
        if (value instanceof Float) {
            Float f = (Float) value;
            if (f.isNaN() || f.isInfinite()) {
                sb.append("null");
            } else {
                sb.append(f);
            }
            return;
        }
        if (value instanceof Number) {
            sb.append(value);
            return;
        }
        if (value instanceof CharSequence || value instanceof Character) {
            appendString(sb, String.valueOf(value));
            return;
        }
        if (value instanceof byte[]) {
            appendString(sb, Base64.getEncoder().encodeToString((byte[]) value));
            return;
        }
        if (value instanceof TemporalAccessor) {
            appendString(sb, value.toString());
            return;
        }
        if (value instanceof java.sql.Date || value instanceof java.sql.Time) {
            appendString(sb, value.toString());
            return;
        }
        if (value instanceof Date) {
            appendString(sb, Instant.ofEpochMilli(((Date) value).getTime()).toString());
            return;
        }
        if (value instanceof SeaTunnelRow) {
            appendNestedRow(sb, (SeaTunnelRow) value);
            return;
        }
        if (value instanceof Map) {
            appendMap(sb, (Map<?, ?>) value);
            return;
        }
        if (value instanceof Collection) {
            appendCollection(sb, (Collection<?>) value);
            return;
        }
        if (value.getClass().isArray()) {
            appendArray(sb, value);
            return;
        }
        appendString(sb, String.valueOf(value));
    }

    static void appendString(StringBuilder sb, String raw) {
        if (raw == null) {
            sb.append("null");
            return;
        }
        sb.append('"');
        int len = raw.length();
        for (int i = 0; i < len; i++) {
            char c = raw.charAt(i);
            switch (c) {
                case '"':
                    sb.append("\\\"");
                    break;
                case '\\':
                    sb.append("\\\\");
                    break;
                case '\b':
                    sb.append("\\b");
                    break;
                case '\f':
                    sb.append("\\f");
                    break;
                case '\n':
                    sb.append("\\n");
                    break;
                case '\r':
                    sb.append("\\r");
                    break;
                case '\t':
                    sb.append("\\t");
                    break;
                default:
                    if (c < 0x20) {
                        sb.append(String.format("\\u%04x", (int) c));
                    } else {
                        sb.append(c);
                    }
                    break;
            }
        }
        sb.append('"');
    }

    private static void appendMap(StringBuilder sb, Map<?, ?> map) {
        sb.append('{');
        boolean first = true;
        for (Map.Entry<?, ?> entry : map.entrySet()) {
            if (!first) {
                sb.append(',');
            }
            appendString(sb, entry.getKey() == null ? "null" : String.valueOf(entry.getKey()));
            sb.append(':');
            appendValue(sb, entry.getValue());
            first = false;
        }
        sb.append('}');
    }

    private static void appendCollection(StringBuilder sb, Collection<?> items) {
        sb.append('[');
        boolean first = true;
        for (Object item : items) {
            if (!first) {
                sb.append(',');
            }
            appendValue(sb, item);
            first = false;
        }
        sb.append(']');
    }

    private static void appendArray(StringBuilder sb, Object array) {
        sb.append('[');
        int len = Array.getLength(array);
        for (int i = 0; i < len; i++) {
            if (i > 0) {
                sb.append(',');
            }
            appendValue(sb, Array.get(array, i));
        }
        sb.append(']');
    }

    private static void appendNestedRow(StringBuilder sb, SeaTunnelRow row) {
        Object[] fields = row.getFields();
        if (fields == null) {
            sb.append("[]");
            return;
        }
        sb.append('[');
        for (int i = 0; i < fields.length; i++) {
            if (i > 0) {
                sb.append(',');
            }
            appendValue(sb, fields[i]);
        }
        sb.append(']');
    }
}

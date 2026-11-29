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

package io.github.leonyoah.stx.proxy.service.support;

import java.util.Objects;

public final class StringUtils {

    private StringUtils() {}

    public static boolean isBlank(CharSequence value) {
        if (value == null) {
            return true;
        }
        for (int i = 0; i < value.length(); i++) {
            if (!Character.isWhitespace(value.charAt(i))) {
                return false;
            }
        }
        return true;
    }

    public static boolean isNotBlank(CharSequence value) {
        return !isBlank(value);
    }

    public static String defaultString(String value) {
        return value == null ? "" : value;
    }

    public static String defaultString(String value, String defaultValue) {
        return value == null ? defaultValue : value;
    }

    public static <T extends CharSequence> T defaultIfBlank(T value, T defaultValue) {
        return isBlank(value) ? defaultValue : value;
    }

    public static String trimToEmpty(String value) {
        return value == null ? "" : value.trim();
    }

    public static String trimToNull(String value) {
        String trimmed = trimToEmpty(value);
        return trimmed.isEmpty() ? null : trimmed;
    }

    public static boolean equals(CharSequence left, CharSequence right) {
        if (left == right) {
            return true;
        }
        if (left == null || right == null) {
            return false;
        }
        return Objects.equals(left.toString(), right.toString());
    }

    public static boolean startsWith(CharSequence value, CharSequence prefix) {
        if (value == null || prefix == null) {
            return value == prefix;
        }
        return value.toString().startsWith(prefix.toString());
    }

    public static String capitalize(String value) {
        if (value == null || value.isEmpty()) {
            return value;
        }
        int first = value.codePointAt(0);
        int title = Character.toTitleCase(first);
        if (first == title) {
            return value;
        }
        return new String(Character.toChars(title)) + value.substring(Character.charCount(first));
    }
}

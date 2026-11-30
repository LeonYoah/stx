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

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class StringUtilsTest {

    @Test
    void blankChecks() {
        assertTrue(StringUtils.isBlank(null));
        assertTrue(StringUtils.isBlank(" \t\n"));
        assertFalse(StringUtils.isBlank(" a "));
        assertTrue(StringUtils.isNotBlank("a"));
    }

    @Test
    void defaultsAndTrim() {
        assertEquals("", StringUtils.defaultString(null));
        assertEquals("x", StringUtils.defaultString(null, "x"));
        assertEquals("3306", StringUtils.defaultIfBlank("  ", "3306"));
        assertEquals("a", StringUtils.defaultIfBlank("a", "b"));
        assertEquals("", StringUtils.trimToEmpty(null));
        assertNull(StringUtils.trimToNull("   "));
        assertEquals("a", StringUtils.trimToNull(" a "));
    }

    @Test
    void equalsStartsWithCapitalize() {
        assertTrue(StringUtils.equals(null, null));
        assertFalse(StringUtils.equals("a", null));
        assertTrue(StringUtils.equals("a", new StringBuilder("a")));
        assertTrue(StringUtils.startsWith("abc", "ab"));
        assertFalse(StringUtils.startsWith(null, "a"));
        assertEquals("Source", StringUtils.capitalize("source"));
        assertEquals("", StringUtils.capitalize(""));
        assertNull(StringUtils.capitalize(null));
    }
}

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

package environment

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	for expected, names := range map[string][]string{"": {"", "  "}, "dev": {"Dev", "开发环境", "development"}, "test": {"testing", "测试", "test"}, "prod": {" prod ", "PRD", "生产", "production"}} {
		for _, s := range names {
			v, err := Parse(s)
			require.NoError(t, err)
			require.Equal(t, expected, v)
		}
	}
	for _, s := range []string{"staging", "preproduction", "unknown"} {
		_, err := Parse(s)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestParseResource(t *testing.T) {
	for expected, names := range map[string][]string{
		Default: {"", "  ", "dev", "Dev", "开发环境", "development"},
		"test":  {"testing", "测试", "test"},
		"prod":  {" prod ", "PRD", "生产", "production"},
	} {
		for _, s := range names {
			v, err := ParseResource(s)
			require.NoError(t, err)
			require.Equal(t, expected, v)
		}
	}
	for _, s := range []string{"staging", "preproduction", "unknown"} {
		_, err := ParseResource(s)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestParseRequired(t *testing.T) {
	for _, s := range []string{"", "  "} {
		_, err := ParseRequired(s)
		require.ErrorIs(t, err, ErrRequired)
	}
	for expected, names := range map[string][]string{
		"dev":  {"dev", "Dev", "开发环境", "development"},
		"test": {"testing", "测试", "test"},
		"prod": {" prod ", "PRD", "生产", "production"},
	} {
		for _, s := range names {
			v, err := ParseRequired(s)
			require.NoError(t, err)
			require.Equal(t, expected, v)
		}
	}
	for _, s := range []string{"staging", "preproduction", "unknown"} {
		_, err := ParseRequired(s)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

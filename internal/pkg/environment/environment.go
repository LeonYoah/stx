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
	"errors"
	"strings"
)

var ErrInvalid = errors.New("invalid environment: use dev, test, prod or an empty string")

func Parse(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case "dev", "development", "开发", "开发环境":
		return "dev", nil
	case "test", "testing", "测试", "测试环境":
		return "test", nil
	case "prod", "production", "prd", "生产", "生产环境":
		return "prod", nil
	}
	return "", ErrInvalid
}

func Legacy(config map[string]any) string {
	var selected string
	for _, key := range []string{"env", "environment"} {
		raw, _ := config[key].(string)
		value, _ := Parse(raw)
		if value == "prod" {
			return value
		}
		if selected == "" {
			selected = value
		}
	}
	return selected
}

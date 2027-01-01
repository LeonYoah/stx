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

package seatunnel

import (
	"path/filepath"
	"strings"
)

const STXJavaProxyHome = "STX_JAVA_PROXY_HOME"

func SupportJarLibDirs(proxyHome, userHome string, installDirs ...string) []string {
	var dirs []string
	if home := strings.TrimSpace(proxyHome); home != "" {
		dirs = append(dirs, filepath.Join(home, "lib"))
	}
	dirs = append(dirs, "/usr/local/lib/stx-agent/lib", "/opt/stx/lib", "/opt/stx/default-lib")
	for _, dir := range installDirs {
		if dir = strings.TrimSpace(dir); dir != "" {
			dirs = append(dirs, filepath.Join(dir, "lib"))
		}
	}
	dirs = append(dirs, "lib")
	if userHome != "" {
		dirs = append(dirs, filepath.Join(userHome, ".stx/agent/lib"))
	}
	return dirs
}

func IsPreviewSinkJarName(name string) bool {
	return name == PreviewSinkDefaultJarName || (filepath.Base(name) == name && strings.HasPrefix(name, "stx-preview-sink-") && strings.HasSuffix(name, ".jar"))
}

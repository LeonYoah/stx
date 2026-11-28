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

package infra

import "strings"

type Type string

const (
	TypeBareMetal       Type = "bare_metal"
	TypeK8sSession      Type = "kubernetes_session"
	TypeK8sAppTemplate  Type = "kubernetes_application_template"
	TypeK8sAppInstance  Type = "kubernetes_application_instance"
	TypeYarnSession     Type = "yarn_session"
	TypeYarnAppTemplate Type = "yarn_application_template"
	TypeYarnAppInstance Type = "yarn_application_instance"
)

type RuntimePlatform string

const (
	PlatformStandalone RuntimePlatform = "standalone"
	PlatformKubernetes RuntimePlatform = "kubernetes"
	PlatformYarn       RuntimePlatform = "yarn"
)

type ExecutionMode string

const (
	ExecutionModeSession     ExecutionMode = "session"
	ExecutionModeApplication ExecutionMode = "application"
)

type DeployMode string

const (
	DeployModeStandalone      DeployMode = "standalone"
	DeployModeK8sSession      DeployMode = "kubernetes_session"
	DeployModeK8sApplication  DeployMode = "kubernetes_application"
	DeployModeYarnSession     DeployMode = "yarn_session"
	DeployModeYarnApplication DeployMode = "yarn_application"
)

const legacyK8s = "kubernetes"

func Effective(v string) string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return string(TypeBareMetal)
	}
	return trimmed
}

func IsBareMetal(v string) bool {
	return Effective(v) == string(TypeBareMetal)
}

func IsK8s(v string) bool {
	eff := Effective(v)
	return eff == legacyK8s || strings.HasPrefix(eff, "kubernetes_")
}

func IsK8sSession(v string) bool {
	eff := Effective(v)
	return eff == string(TypeK8sSession) || eff == legacyK8s
}

func IsK8sAppTemplate(v string) bool {
	return Effective(v) == string(TypeK8sAppTemplate)
}

func IsK8sAppInstance(v string) bool {
	return Effective(v) == string(TypeK8sAppInstance)
}

func IsYarn(v string) bool {
	eff := Effective(v)
	return eff == "yarn" || strings.HasPrefix(eff, "yarn_")
}

func IsApplication(v string) bool {
	eff := Effective(v)
	return eff == string(TypeK8sAppTemplate) ||
		eff == string(TypeK8sAppInstance) ||
		eff == string(TypeYarnAppTemplate) ||
		eff == string(TypeYarnAppInstance)
}

func IsSession(v string) bool {
	return !IsApplication(v)
}

func PlatformOf(v string) RuntimePlatform {
	switch {
	case IsK8s(v):
		return PlatformKubernetes
	case IsYarn(v):
		return PlatformYarn
	default:
		return PlatformStandalone
	}
}

func ExecutionModeOf(v string) ExecutionMode {
	if IsApplication(v) {
		return ExecutionModeApplication
	}
	return ExecutionModeSession
}

func DeployModeOf(v string) DeployMode {
	switch PlatformOf(v) {
	case PlatformKubernetes:
		if IsApplication(v) {
			return DeployModeK8sApplication
		}
		return DeployModeK8sSession
	case PlatformYarn:
		if IsApplication(v) {
			return DeployModeYarnApplication
		}
		return DeployModeYarnSession
	default:
		return DeployModeStandalone
	}
}

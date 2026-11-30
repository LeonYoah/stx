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

package host

import "errors"

var (
	errK8sManagerNotConfigured = errors.New("host: k8s client manager not configured")

	ErrHostNotFound = errors.New("host: host not found")

	ErrHostNameDuplicate = errors.New("host: host name already exists")

	ErrHostIPInvalid = errors.New("host: invalid IP address format")

	ErrHostIPDuplicate = errors.New("host: host IP address already exists")

	ErrHostHasCluster = errors.New("host: host is associated with clusters and cannot be deleted")

	ErrHostHasRunningNode = errors.New("host: host has running cluster nodes; stop them before delete")

	ErrHostNameEmpty = errors.New("host: host name cannot be empty")

	ErrHostTypeInvalid = errors.New("host: invalid host type, must be bare_metal, docker, or kubernetes")

	ErrDockerAPIURLInvalid = errors.New("host: invalid Docker API URL format, must be tcp://host:port or unix:///path")

	ErrK8sAPIURLInvalid = errors.New("host: invalid Kubernetes API URL format, must be https://host:port")

	ErrK8sCredentialsRequired = errors.New("host: kubernetes host requires kubeconfig or token")

	ErrK8sAuthModeInvalid = errors.New("host: unsupported kubernetes auth mode, must be kubeconfig or token (in_cluster is only available inside a pod)")

	ErrK8sAccessModeInvalid = errors.New("host: unsupported kubernetes access mode, must be in_cluster or external")

	ErrK8sKubeconfigInvalid = errors.New("host: invalid kubeconfig content")

	ErrLocalClusterUnavailable = errors.New("host: local kubernetes cluster registration is only available inside a pod")
)

const (
	ErrCodeHostNotFound           = 2001
	ErrCodeHostNameDuplicate      = 2002
	ErrCodeHostIPInvalid          = 2003
	ErrCodeHostHasCluster         = 2004
	ErrCodeHostTypeInvalid        = 2005
	ErrCodeDockerAPIURLInvalid    = 2006
	ErrCodeK8sAPIURLInvalid       = 2007
	ErrCodeK8sCredentialsRequired = 2008
	ErrCodeHostIPDuplicate        = 2009
)

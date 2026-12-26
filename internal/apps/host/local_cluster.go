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

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

const LocalClusterHostName = "local"

var detectLocalRuntime = k8s.DetectLocalRuntime

var probeLocalCluster = func(ctx context.Context, svc *Service, host *Host) *K8sTestConnectionResult {
	mgr := k8s.NewClientManager(K8sCredentialsLoaderFromRepository(svc.repo))
	cred := &k8s.Credentials{AuthMode: k8s.AuthModeInCluster, Namespace: host.K8sNamespace}
	return runK8sProbe(ctx, mgr, host.ID, host.K8sNamespace, cred)
}

type LocalClusterInfo struct {
	Available        bool     `json:"available"`
	Namespace        string   `json:"namespace,omitempty"`
	ServiceAccount   string   `json:"service_account,omitempty"`
	APIURL           string   `json:"api_url,omitempty"`
	TargetNamespaces []string `json:"target_namespaces"`
	HostID           uint     `json:"host_id,omitempty"`
	HostName         string   `json:"host_name,omitempty"`
	Environment      string   `json:"environment"`
	Dismissed        bool     `json:"dismissed"`
}

func localClusterDataDir() string {
	if dir := strings.TrimSpace(os.Getenv("STX_DATA_DIR")); dir != "" {
		return dir
	}
	return "data"
}

func localClusterDismissedPath() string {
	return filepath.Join(localClusterDataDir(), "k8s-local-cluster.dismissed")
}

func localClusterDismissed() bool {
	_, err := os.Stat(localClusterDismissedPath())
	return err == nil
}

func writeLocalClusterDismissedMarker() error {
	path := localClusterDismissedPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

func clearLocalClusterDismissedMarker() error {
	if err := os.Remove(localClusterDismissedPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func inferK8sAccessMode(authMode string) string {
	if strings.TrimSpace(authMode) == string(k8s.AuthModeInCluster) {
		return string(k8s.AccessModeInCluster)
	}
	return string(k8s.AccessModeExternal)
}

func (s *Service) LocalClusterInfo(ctx context.Context) (*LocalClusterInfo, error) {
	runtime := detectLocalRuntime()
	info := &LocalClusterInfo{
		Available:        runtime.InPod,
		Dismissed:        localClusterDismissed(),
		TargetNamespaces: []string{},
	}
	if runtime.InPod {
		info.Namespace = runtime.Namespace
		info.ServiceAccount = runtime.ServiceAccount
		info.APIURL = runtime.APIURL
		if len(runtime.TargetNamespaces) > 0 {
			info.TargetNamespaces = runtime.TargetNamespaces
		}
	}
	existing, err := s.repo.GetLocalClusterHost(ctx)
	if err != nil && !errors.Is(err, ErrHostNotFound) {
		return nil, err
	}
	if existing != nil {
		info.HostID = existing.ID
		info.HostName = existing.Name
		info.Environment = existing.Environment
	}
	return info, nil
}

func (s *Service) EnsureLocalCluster(ctx context.Context, explicit bool) (*Host, error) {
	return s.ensureLocalCluster(ctx, explicit, "")
}

func (s *Service) ensureLocalCluster(ctx context.Context, explicit bool, rawEnv string) (*Host, error) {
	env, err := environment.ParseResource(rawEnv)
	if err != nil {
		return nil, err
	}
	runtime := detectLocalRuntime()
	if explicit {
		if err := clearLocalClusterDismissedMarker(); err != nil {
			return nil, err
		}
	}
	if !runtime.InPod {
		return nil, ErrLocalClusterUnavailable
	}
	if !explicit && localClusterDismissed() {
		return nil, nil
	}
	existing, err := s.repo.GetLocalClusterHost(ctx)
	if err != nil && !errors.Is(err, ErrHostNotFound) {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	name := LocalClusterHostName
	for i := 2; ; i++ {
		_, err := s.repo.GetByName(ctx, name)
		if errors.Is(err, ErrHostNotFound) {
			break
		}
		if err != nil {
			return nil, err
		}
		name = fmt.Sprintf("%s-%d", LocalClusterHostName, i)
	}
	namespace := "default"
	if len(runtime.TargetNamespaces) > 0 {
		namespace = runtime.TargetNamespaces[0]
	}
	host := &Host{
		Name:          name,
		Environment:   env,
		HostType:      HostTypeKubernetes,
		Status:        HostStatusPending,
		K8sAuthMode:   string(k8s.AuthModeInCluster),
		K8sAccessMode: string(k8s.AccessModeInCluster),
		K8sAPIURL:     runtime.APIURL,
		K8sNamespace:  namespace,
	}
	if err := s.repo.Create(ctx, host); err != nil {
		return nil, err
	}
	if result := probeLocalCluster(ctx, s, host); result != nil && result.Connected {
		s.updateK8sVersionAfterProbe(ctx, host.ID, result.ServerVersion, string(result.PermissionMode), result.CredentialExpiresAt)
		host, _ = s.repo.GetByID(ctx, host.ID)
	}
	return host, nil
}

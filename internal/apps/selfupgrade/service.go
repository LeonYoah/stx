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

package selfupgrade

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LeonYoah/stx/install"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	stxversion "github.com/LeonYoah/stx/internal/version"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

func DefaultAssetCatalog() []AssetSpec {
	return []AssetSpec{
		{ID: "bundle", Name: fmt.Sprintf("stx-upgrade-linux-%s.tar.gz", runtimeGOARCH()), Description: "Unified self-upgrade bundle", Required: true},
		{ID: "stx", Name: fmt.Sprintf("stx-%s-%s", runtimeGOOS(), runtimeGOARCH()), Description: "Control plane binary", Required: true},
		{ID: "agent", Name: fmt.Sprintf("stx-agent-%s-%s", runtimeGOOS(), runtimeGOARCH()), Description: "Agent binary", Required: true},
		{ID: "proxy", Name: "stx-java-proxy-*.jar", Description: "All Java Proxy jars", Required: true, Glob: true},
		{ID: "frontend", Name: "frontend-standalone-*.tar.gz", Description: "Frontend standalone", Required: false, Glob: true},
	}
}

func runtimeGOOS() string {
	if v := os.Getenv("STX_SELF_UPGRADE_GOOS"); v != "" {
		return v
	}
	return runtime.GOOS
}

func runtimeGOARCH() string {
	if v := os.Getenv("STX_SELF_UPGRADE_GOARCH"); v != "" {
		return v
	}
	return runtime.GOARCH
}

var defaultGHProxyNodes = []string{
	"https://v4.gh-proxy.org",
	"https://gh-proxy.org",
	"https://v6.gh-proxy.org",
	"https://cdn.gh-proxy.org",
	"https://axisnow.gh-proxy.org",
	"https://gh-proxy.com",
}

func IsRunningInDocker() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if os.Getenv("STX_RUNTIME_MODE") == "docker" || os.Getenv("DOCKER_CONTAINER") == "true" {
		return true
	}
	if data, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		content := string(data)
		if strings.Contains(content, "docker") || strings.Contains(content, "containerd") || strings.Contains(content, "kubepods") {
			return true
		}
	}
	return false
}

func kubernetesHelmUpgradeCmd(targetVersion string) string {
	release := strings.TrimSpace(os.Getenv("STX_HELM_RELEASE"))
	if release == "" {
		release = "stx"
	}
	ns := strings.TrimSpace(os.Getenv("STX_POD_NAMESPACE"))
	if ns == "" {
		ns = "stx"
	}
	ver := strings.TrimPrefix(strings.TrimSpace(targetVersion), "v")
	if ver == "" {
		ver = "<version>"
	}
	return fmt.Sprintf("helm upgrade %s oci://ghcr.io/leonyoah/charts/stx --version %s -n %s --reuse-values", release, ver, ns)
}

func currentDeploymentType() string {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return "kubernetes"
	}
	if IsRunningInDocker() {
		return "docker"
	}
	return "host"
}

type Service struct {
	mu sync.Mutex

	stagingDir  string
	historyPath string
	httpClient  *http.Client
	dlClient    *http.Client
	mockMode    bool
	allowSim    bool

	checked              bool
	updateAvailable      bool
	agentRollbackRunning bool
	latestVersion        string
	releaseURL           string
	lastCheck            *CheckResult

	stage   StageState
	task    *TaskState
	cancelF context.CancelFunc

	taskWg sync.WaitGroup

	fleet       AgentFleet
	rollout     RolloutOptions
	agentLibDir string
	catchingUp  map[uint]bool
}

func NewService(dataDir string) *Service {
	if dataDir == "" {
		dataDir = "./data"
	}

	dataDir = absPath(dataDir)
	staging := filepath.Join(dataDir, "self-upgrade")
	_ = os.MkdirAll(staging, 0o755)
	history := filepath.Join(staging, "history.json")

	env := ""
	if config.Config.App.Env != "" {
		env = config.Config.App.Env
	}
	mock := os.Getenv("STX_SELF_UPGRADE_MOCK") == "1"
	allowSim := env != "production" || mock

	s := &Service{
		stagingDir:  staging,
		historyPath: history,
		httpClient:  &http.Client{Timeout: 20 * time.Second},
		dlClient: &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ResponseHeaderTimeout: 15 * time.Second,
		}},
		mockMode: mock,
		allowSim: allowSim,
		stage: StageState{
			Status:      StatusIdle,
			Assets:      initialAssets(),
			Cancellable: false,
		},
	}
	s.resumeAfterRestart()
	return s
}

func initialAssets() []AssetState {
	specs := DefaultAssetCatalog()
	out := make([]AssetState, 0, len(specs))
	for _, spec := range specs {
		out = append(out, AssetState{AssetSpec: spec, Status: AssetPending})
	}
	return out
}

func (s *Service) Status() StatusResponse {
	info := stxversion.Current()
	agents, outdated := s.agentVersions(context.Background(), info.Version)
	restartPlanInfo := s.RestartPlanPreview()
	s.mu.Lock()
	defer s.mu.Unlock()
	overall := StatusIdle
	if s.task != nil {
		overall = s.task.Status

		if s.task.DryRun && s.task.Status != StatusUpgrading && s.stage.Status == StatusStaged {
			overall = StatusStaged
		}
	} else if s.stage.Status == StatusStaged {
		overall = StatusStaged
	} else if s.stage.Status == StatusStaging || s.stage.Status == StatusFailed {
		overall = s.stage.Status
	} else if s.checked {
		if s.updateAvailable {
			overall = StatusAvailable
		} else {
			overall = StatusUpToDate
		}
	} else if s.lastCheck != nil && s.lastCheck.ErrorCode == CodeCheckFail {
		overall = StatusFailed
	}
	deploymentType := currentDeploymentType()
	upgradeCmd := ""
	switch deploymentType {
	case "kubernetes":
		upgradeCmd = kubernetesHelmUpgradeCmd(s.latestVersion)
	case "docker":
		upgradeCmd = "docker compose pull && docker compose up -d"
	}
	arch := fmt.Sprintf("%s/%s", runtimeGOOS(), runtimeGOARCH())
	resp := StatusResponse{
		CurrentVersion:          info.Version,
		GitCommit:               info.GitCommit,
		BuildTime:               info.BuildTime,
		LatestVersion:           s.latestVersion,
		UpdateAvailable:         s.updateAvailable,
		Checked:                 s.checked,
		OverallStatus:           overall,
		Stage:                   cloneStage(s.stage),
		LastCheck:               s.lastCheck,
		MockMode:                s.mockMode,
		DeploymentType:          deploymentType,
		DockerComposeUpgradeCmd: upgradeCmd,
		Architecture:            arch,
		Agents:                  agents,
		AgentsOutdated:          outdated,
		RestartPlan:             restartPlanInfo,
		StagingDir:              s.stagingDir,
		StagedCandidates:        scanStagedCandidates(s.stagingDir, info.Version),
	}
	if s.task != nil {
		cp := *s.task
		cp.Steps = append([]StepState(nil), s.task.Steps...)
		cp.Restarts = append([]ProcessRestart(nil), s.task.Restarts...)
		cp.AgentNodes = append([]AgentNodeUpgrade(nil), s.task.AgentNodes...)
		resp.ActiveTask = &cp
	}
	return resp
}

func (s *Service) Check(ctx context.Context, req CheckRequest) (*CheckResult, error) {
	if err := s.beginExclusive("check"); err != nil {
		return nil, err
	}
	defer s.endExclusive()

	if s.allowSim {
		switch req.SimulateFailure {
		case CodeCheckFail:
			result := &CheckResult{
				CurrentVersion: stxversion.Current().Version,
				CheckedAt:      time.Now().UTC().Format(time.RFC3339),
				ErrorCode:      CodeCheckFail,
				Message:        "failed to reach release metadata",
			}
			s.mu.Lock()
			s.lastCheck = result
			s.checked = false
			s.updateAvailable = false
			s.latestVersion = ""
			s.mu.Unlock()
			return result, ErrCheckFail
		case CodeAlreadyLatest:
			cur := stxversion.Current().Version
			result := &CheckResult{
				CurrentVersion:  cur,
				LatestVersion:   cur,
				UpdateAvailable: false,
				CheckedAt:       time.Now().UTC().Format(time.RFC3339),
				Message:         "already latest",
				ErrorCode:       CodeAlreadyLatest,
			}
			s.mu.Lock()
			s.checked = true
			s.updateAvailable = false
			s.latestVersion = cur
			s.lastCheck = result
			s.mu.Unlock()
			return result, nil
		}
	}

	if req.ForceLatest != "" {
		if err := validateTargetVersion(req.ForceLatest); err != nil {
			return nil, err
		}
	}
	cur := stxversion.Current().Version
	latest, url, err := s.resolveLatest(ctx, req.ForceLatest)
	if err == nil {

		err = validateTargetVersion(latest)
	}
	if err != nil {
		result := &CheckResult{
			CurrentVersion: cur,
			CheckedAt:      time.Now().UTC().Format(time.RFC3339),
			ErrorCode:      CodeCheckFail,
			Message:        err.Error(),
		}
		s.mu.Lock()
		s.lastCheck = result
		s.checked = false
		s.updateAvailable = false
		s.latestVersion = ""
		s.mu.Unlock()
		return result, fmt.Errorf("%w: %v", ErrCheckFail, err)
	}

	prereleaseIgnored := req.ForceLatest == "" && isPrereleaseVersion(latest)
	if prereleaseIgnored {
		latest, url = cur, ""
	}
	available := stxversion.Compare(cur, latest) < 0
	result := &CheckResult{
		CurrentVersion:  cur,
		LatestVersion:   latest,
		UpdateAvailable: available,
		ReleaseURL:      url,
		CheckedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	if !available {
		result.Message = "already latest"
		if prereleaseIgnored {
			result.Message = "already latest (latest release is a pre-release and is ignored)"
		}
		result.ErrorCode = CodeAlreadyLatest
	}

	s.mu.Lock()
	s.checked = true
	s.updateAvailable = available
	s.latestVersion = latest
	s.releaseURL = url
	if s.reconcileStageAfterCheckLocked(cur, latest, available) && s.stage.Status == StatusStaged {
		result.StagedVersion = s.stage.TargetVersion
		result.StagePreserved = true
	}
	s.lastCheck = result
	s.mu.Unlock()
	return result, nil
}

func (s *Service) reconcileStageAfterCheckLocked(cur, latest string, available bool) bool {
	if s.agentRollbackRunning || s.stage.Status == StatusStaging || (s.task != nil && (s.task.Status == StatusStaging || s.task.Status == StatusUpgrading)) {
		return true
	}
	if available && s.task != nil && s.task.Status != StatusStaging && s.task.Status != StatusUpgrading {
		if s.task.Kind == "agent_rollout" || stxversion.Compare(s.task.TargetVersion, latest) < 0 || s.task.Status == StatusFailed || s.task.Status == StatusCancelled {
			s.task = nil
		}
	}
	if s.stage.Status == StatusStaged {
		if s.stagedPackageUsableLocked(cur) {
			return true
		}

		if s.task != nil && s.task.Kind == "stage" && s.task.Status == StatusStaged {
			s.task = nil
		}
		s.stage = StageState{Status: StatusIdle, Assets: initialAssets(), Message: "previously staged package is missing or no longer newer than the current version"}
	}
	if available {
		msg := s.stage.Message
		s.stage = StageState{Status: StatusIdle, Assets: initialAssets(), TargetVersion: latest, Message: msg}
	}
	return false
}

func (s *Service) stagedPackageUsableLocked(cur string) bool {
	target := s.stage.TargetVersion
	if validateTargetVersion(target) != nil || stxversion.Compare(cur, target) >= 0 {
		return false
	}
	ready := 0
	for _, asset := range s.stage.Assets {
		if asset.Status != AssetReady {
			continue
		}
		if asset.Path == "" {
			return false
		}
		fi, err := os.Stat(asset.Path)
		if err != nil {
			return false
		}
		if fi.Mode().IsRegular() && asset.Size > 0 && fi.Size() != asset.Size {
			return false
		}
		ready++
	}
	return ready > 0
}

func (s *Service) resolveLatest(ctx context.Context, force string) (string, string, error) {
	if force != "" {
		v := stxversion.Normalize(force)
		return v, fmt.Sprintf("https://github.com/LeonYoah/stx/releases/tag/v%s", v), nil
	}
	if s.mockMode {
		cur := stxversion.Current().Version
		parts := strings.Split(cur, ".")
		if len(parts) >= 3 {

			var patch int
			fmt.Sscanf(parts[2], "%d", &patch)
			latest := fmt.Sprintf("%s.%s.%d", parts[0], parts[1], patch+1)
			return latest, fmt.Sprintf("https://github.com/LeonYoah/stx/releases/tag/v%s", latest), nil
		}
		return "1.0.1", "https://github.com/LeonYoah/stx/releases/tag/v1.0.1", nil
	}

	owner := envOr("STX_GITHUB_OWNER", "LeonYoah")
	repo := envOr("STX_GITHUB_REPO", "stx")

	directCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	latestAPI := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/latest", owner, repo)
	if req, err := http.NewRequestWithContext(directCtx, http.MethodGet, latestAPI, nil); err == nil {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "stx-self-upgrade")
		if resp, doErr := s.httpClient.Do(req); doErr == nil && resp.StatusCode < 300 {
			defer resp.Body.Close()
			var payload struct {
				TagName string `json:"tag_name"`
				HTMLURL string `json:"html_url"`
			}
			if decErr := json.NewDecoder(resp.Body).Decode(&payload); decErr == nil && payload.TagName != "" {
				return stxversion.Normalize(payload.TagName), payload.HTMLURL, nil
			}
		} else if resp != nil {
			resp.Body.Close()
		}
	}

	for _, node := range defaultGHProxyNodes {
		mirrorURL := fmt.Sprintf("%s/https://github.com/%s/%s/releases/latest", strings.TrimRight(node, "/"), owner, repo)
		proxyCtx, pCancel := context.WithTimeout(ctx, 4*time.Second)
		pReq, pErr := http.NewRequestWithContext(proxyCtx, http.MethodHead, mirrorURL, nil)
		if pErr == nil {
			pClient := &http.Client{
				Timeout: 4 * time.Second,
				CheckRedirect: func(req *http.Request, via []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}
			pResp, pDoErr := pClient.Do(pReq)
			if pDoErr == nil {
				loc := pResp.Header.Get("Location")
				pResp.Body.Close()
				pCancel()
				if loc != "" && strings.Contains(loc, "/tag/") {
					parts := strings.Split(loc, "/tag/")
					tag := parts[len(parts)-1]
					return stxversion.Normalize(tag), fmt.Sprintf("https://github.com/%s/%s/releases/tag/%s", owner, repo, tag), nil
				}
			} else {
				pCancel()
			}
		} else {
			pCancel()
		}
	}

	return "", "", fmt.Errorf("%w: direct GitHub and gh-proxy mirrors are all unreachable", ErrNetworkUnreachable)
}

func isPrereleaseVersion(v string) bool {
	return strings.Contains(stxversion.Normalize(v), "-")
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (s *Service) StartDownload(ctx context.Context, req StageDownloadRequest) (*TaskState, error) {
	s.mu.Lock()
	if !s.mockMode {
		switch currentDeploymentType() {
		case "kubernetes":
			cmd := kubernetesHelmUpgradeCmd(s.latestVersion)
			s.mu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrInvalid(), locale.Pick(ctx,
				"Kubernetes 部署的控制面由 Helm 镜像管理，请执行 "+cmd+" 升级控制面",
				"Kubernetes control plane is managed via Helm; upgrade with "+cmd,
			))
		case "docker":
			s.mu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrInvalid(), locale.Pick(ctx,
				"Docker 容器部署无需下载宿主机整合包，请通过 docker compose pull && docker compose up -d 升级服务端镜像",
				"Docker deployment does not need host bundles; upgrade via docker compose pull && docker compose up -d",
			))
		}
	}
	if !s.checked || !s.updateAvailable {
		s.mu.Unlock()
		if s.checked && !s.updateAvailable {
			return nil, ErrAlreadyLatest
		}
		return nil, fmt.Errorf("%w: check for updates first", ErrInvalid())
	}
	if s.stage.Status == StatusStaging || (s.task != nil && (s.task.Status == StatusStaging || s.task.Status == StatusUpgrading)) {
		s.mu.Unlock()
		return nil, ErrConcurrentUpgrade
	}
	target := req.TargetVersion
	if target == "" {
		target = s.latestVersion
	}
	if err := validateTargetVersion(target); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	sim := ""
	if s.allowSim {
		sim = req.SimulateFailure
	}
	if sim == CodeDiskFull {
		s.mu.Unlock()
		return nil, ErrDiskFull
	}
	if sim == CodeConcurrentUpgrade {
		s.mu.Unlock()
		return nil, ErrConcurrentUpgrade
	}

	taskID := uuid.NewString()
	now := time.Now().UTC()
	task := &TaskState{
		ID:            taskID,
		Kind:          "stage",
		Status:        StatusStaging,
		TargetVersion: target,
		Cancellable:   true,
		StartedAt:     &now,
	}
	s.task = task
	s.stage = StageState{
		Mode:          ModeOnline,
		Status:        StatusStaging,
		Progress:      0,
		TargetVersion: target,
		Assets:        initialAssets(),
		Cancellable:   true,
		Message:       "downloading release assets",
	}
	runCtx, cancel := context.WithCancel(locale.WithLocale(context.Background(), locale.FromContext(ctx)))
	s.cancelF = cancel

	cp := *task
	s.mu.Unlock()

	s.taskWg.Add(1)
	go func() {
		defer s.taskWg.Done()
		s.runDownload(runCtx, taskID, target, sim)
	}()
	return &cp, nil
}

func ErrInvalid() error {
	return fmt.Errorf("%s", CodeInvalidRequest)
}

func (s *Service) runDownload(ctx context.Context, taskID, target, sim string) {
	if s.mockMode {
		s.runMockDownload(ctx, taskID, target, sim)
		return
	}
	s.runRealDownload(ctx, taskID, target, sim)
}

func (s *Service) runMockDownload(ctx context.Context, taskID, target, sim string) {
	assets := DefaultAssetCatalog()
	for i, spec := range assets {
		select {
		case <-ctx.Done():
			s.failStage(taskID, ErrCancelled, CodeCancelled, "staging cancelled")
			return
		default:
		}

		s.mu.Lock()
		if i < len(s.stage.Assets) {
			s.stage.Assets[i].Status = AssetLoading
			s.stage.Progress = int(float64(i) / float64(len(assets)) * 100)
			s.stage.Message = "downloading " + spec.Name
		}
		s.mu.Unlock()

		time.Sleep(180 * time.Millisecond)

		if sim == CodeDownloadPartial && i == len(assets)/2 {
			s.mu.Lock()
			if i < len(s.stage.Assets) {
				s.stage.Assets[i].Status = AssetFailed
				s.stage.Assets[i].Message = "connection reset while downloading"
			}
			s.mu.Unlock()
			s.failStage(taskID, ErrDownloadPartial, CodeDownloadPartial, "partial download failure on "+spec.Name)
			return
		}

		path, size, err := s.materializeAsset(target, spec)
		if err != nil {
			s.mu.Lock()
			if i < len(s.stage.Assets) {
				s.stage.Assets[i].Status = AssetFailed
				s.stage.Assets[i].Message = err.Error()
			}
			s.mu.Unlock()
			s.failStage(taskID, ErrDownloadPartial, CodeDownloadPartial, err.Error())
			return
		}

		s.mu.Lock()
		if i < len(s.stage.Assets) {
			s.stage.Assets[i].Status = AssetReady
			s.stage.Assets[i].Path = path
			s.stage.Assets[i].Size = size
			s.stage.Progress = int(float64(i+1) / float64(len(assets)) * 100)
		}
		s.mu.Unlock()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	now := time.Now().UTC()
	s.stage.Status = StatusStaged
	s.stage.Progress = 100
	s.stage.Message = "assets staged in local cache"
	s.stage.Cancellable = false
	s.task.Status = StatusStaged
	s.task.Cancellable = false
	s.task.CompletedAt = &now
	s.cancelF = nil
}

func (s *Service) runRealDownload(ctx context.Context, taskID, target, sim string) {
	startedAt := time.Now()
	owner := envOr("STX_GITHUB_OWNER", "LeonYoah")
	repo := envOr("STX_GITHUB_REPO", "stx")
	arch := runtimeGOARCH()
	tag := "v" + stxversion.Normalize(target)
	ctx = logger.WithFields(ctx,
		zap.String("task_id", taskID),
		zap.String("target_version", target),
		zap.String("arch", arch),
	)
	dir, dirErr := s.versionStagingDir(target)
	if dirErr != nil {
		s.failStage(taskID, dirErr, CodeInvalidRequest, dirErr.Error())
		return
	}
	_ = os.MkdirAll(dir, 0o755)

	bundleName := fmt.Sprintf("stx-upgrade-%s-linux-%s.tar.gz", tag, arch)
	bundleAlias := fmt.Sprintf("stx-upgrade-linux-%s.tar.gz", arch)
	destPath := filepath.Join(dir, bundleName)

	logger.Info(ctx, "self-upgrade bundle download started",
		zap.String("bundle", bundleName),
	)

	s.mu.Lock()
	if len(s.stage.Assets) > 0 {
		s.stage.Assets[0].Status = AssetLoading
	}
	s.stage.Message = "downloading " + bundleName
	s.stage.Progress = 5
	s.mu.Unlock()

	err := s.downloadWithFallback(ctx, owner, repo, tag, bundleName, destPath, func(done, total int64) {
		if total > 0 {
			pct := int(float64(done) / float64(total) * 85.0)
			s.mu.Lock()
			s.stage.Progress = pct
			s.stage.Message = fmt.Sprintf("downloading %s (%d%%)", bundleName, pct)
			s.mu.Unlock()
		}
	})

	if err != nil {
		logger.Warn(ctx, "self-upgrade versioned bundle download failed, falling back to alias",
			zap.String("bundle", bundleName),
			zap.String("fallback", bundleAlias),
			zap.Error(err),
		)

		err = s.downloadWithFallback(ctx, owner, repo, tag, bundleAlias, destPath, func(done, total int64) {
			if total > 0 {
				pct := int(float64(done) / float64(total) * 85.0)
				s.mu.Lock()
				s.stage.Progress = pct
				s.stage.Message = fmt.Sprintf("downloading %s (%d%%)", bundleAlias, pct)
				s.mu.Unlock()
			}
		})
	}

	if err != nil {
		stxName := fmt.Sprintf("stx-linux-%s", arch)
		logger.Warn(ctx, "self-upgrade alias bundle download failed, falling back to standalone binary",
			zap.String("fallback", stxName),
			zap.Error(err),
		)
		stxDest := filepath.Join(dir, stxName)
		err = s.downloadWithFallback(ctx, owner, repo, tag, stxName, stxDest, func(done, total int64) {
			if total > 0 {
				pct := int(float64(done) / float64(total) * 85.0)
				s.mu.Lock()
				s.stage.Progress = pct
				s.stage.Message = fmt.Sprintf("downloading %s (%d%%)", stxName, pct)
				s.mu.Unlock()
			}
		})
		if err != nil {
			s.failStage(taskID, err, ErrorCode(err), err.Error())
			return
		}
	} else {

		s.mu.Lock()
		s.stage.Progress = 90
		s.stage.Message = "unpacking upgrade bundle"
		s.mu.Unlock()

		if uErr := unpackTarGz(destPath, dir); uErr != nil {
			s.failStage(taskID, uErr, CodeBadOfflineImport, "unpack failed: "+uErr.Error())
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	s.refreshStagedAssets(dir)
	now := time.Now().UTC()
	s.stage.Status = StatusStaged
	s.stage.Progress = 100
	s.stage.Message = "assets staged and verified in local cache"
	s.stage.Cancellable = false
	s.task.Status = StatusStaged
	s.task.Cancellable = false
	s.task.CompletedAt = &now
	s.cancelF = nil
	logger.Info(ctx, "self-upgrade bundle staged",
		zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
	)
}

func (s *Service) downloadWithFallback(ctx context.Context, owner, repo, tag, assetName, destPath string, progressCb func(done, total int64)) error {
	candidates := []string{
		fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s", owner, repo, tag, assetName),
	}
	for _, node := range defaultGHProxyNodes {
		candidates = append(candidates, fmt.Sprintf("%s/https://github.com/%s/%s/releases/download/%s/%s", strings.TrimRight(node, "/"), owner, repo, tag, assetName))
	}

	var lastErr error
	for _, candidateURL := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, candidateURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "stx-self-upgrade")

		resp, err := s.dlClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, candidateURL)
			continue
		}

		tmpPath := destPath + ".part"
		out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			resp.Body.Close()
			return err
		}

		total := resp.ContentLength
		hasher := sha256.New()
		var downloaded atomic.Int64
		stall := make(chan struct{})
		go func() {
			var last int64
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stall:
					return
				case <-ticker.C:
				}
				cur := downloaded.Load()
				if cur == last {
					resp.Body.Close()
					return
				}
				last = cur
			}
		}()
		buf := make([]byte, 32*1024)
		success := true

		for {
			select {
			case <-ctx.Done():
				out.Close()
				resp.Body.Close()
				close(stall)
				_ = os.Remove(tmpPath)
				return ErrCancelled
			default:
			}

			n, rErr := resp.Body.Read(buf)
			if n > 0 {
				_, _ = hasher.Write(buf[:n])
				if _, wErr := out.Write(buf[:n]); wErr != nil {
					lastErr = wErr
					success = false
					break
				}
				cur := downloaded.Add(int64(n))
				if progressCb != nil {
					progressCb(cur, total)
				}
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				lastErr = rErr
				success = false
				break
			}
		}

		close(stall)
		out.Close()
		resp.Body.Close()

		if !success {
			_ = os.Remove(tmpPath)
			continue
		}

		if err := os.Rename(tmpPath, destPath); err != nil {
			_ = os.Remove(tmpPath)
			return err
		}

		shaURL := candidateURL + ".sha256"
		shaReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, shaURL, nil)
		if shaReq != nil {
			shaReq.Header.Set("User-Agent", "stx-self-upgrade")
			if shaResp, sErr := s.httpClient.Do(shaReq); sErr == nil && shaResp.StatusCode == http.StatusOK {
				shaBody, _ := io.ReadAll(io.LimitReader(shaResp.Body, 128))
				shaResp.Body.Close()
				fields := strings.Fields(string(shaBody))
				if len(fields) > 0 {
					expectedSha := strings.ToLower(strings.TrimSpace(fields[0]))
					actualSha := hex.EncodeToString(hasher.Sum(nil))
					if expectedSha != "" && actualSha != expectedSha {
						_ = os.Remove(destPath)
						return fmt.Errorf("sha256 mismatch for %s: want %s, got %s", assetName, expectedSha, actualSha)
					}
				}
			}
		}

		return nil
	}

	if lastErr != nil {
		return fmt.Errorf("%w: %v", ErrDownloadPartial, lastErr)
	}
	return ErrDownloadPartial
}

func (s *Service) refreshStagedAssets(dir string) {
	for i := range s.stage.Assets {
		switch s.stage.Assets[i].ID {
		case "bundle":
			matches, _ := filepath.Glob(filepath.Join(dir, "stx-upgrade-*.tar.gz"))
			if len(matches) > 0 {
				s.stage.Assets[i].Status = AssetReady
				s.stage.Assets[i].Path = matches[0]
				if fi, err := os.Stat(matches[0]); err == nil {
					s.stage.Assets[i].Size = fi.Size()
				}
			}
		case "stx":
			stxPath := filepath.Join(dir, "stx")
			if _, err := os.Stat(stxPath); err == nil {
				s.stage.Assets[i].Status = AssetReady
				s.stage.Assets[i].Path = stxPath
			} else {
				matches, _ := filepath.Glob(filepath.Join(dir, "stx-*"))
				if len(matches) > 0 {
					s.stage.Assets[i].Status = AssetReady
					s.stage.Assets[i].Path = matches[0]
				}
			}
		case "agent":
			agentPath := filepath.Join(dir, "lib", "agent")
			matches, _ := filepath.Glob(filepath.Join(agentPath, "stx-agent-*"))
			if len(matches) == 0 {
				matches, _ = filepath.Glob(filepath.Join(dir, "stx-agent-*"))
			}
			if len(matches) > 0 {
				s.stage.Assets[i].Status = AssetReady
				s.stage.Assets[i].Path = matches[0]
			}
		case "proxy":
			matches, _ := filepath.Glob(filepath.Join(dir, "lib", "stx-java-proxy-*.jar"))
			if len(matches) == 0 {
				matches, _ = filepath.Glob(filepath.Join(dir, "stx-java-proxy-*.jar"))
			}
			if len(matches) > 0 {
				s.stage.Assets[i].Status = AssetReady
				s.stage.Assets[i].Path = matches[0]
			}
		case "frontend":
			feDir := filepath.Join(dir, "frontend")
			if fi, err := os.Stat(feDir); err == nil && fi.IsDir() {
				s.stage.Assets[i].Status = AssetReady
				s.stage.Assets[i].Path = feDir
			} else {
				matches, _ := filepath.Glob(filepath.Join(dir, "frontend-standalone-*.tar.gz"))
				if len(matches) > 0 {
					s.stage.Assets[i].Status = AssetReady
					s.stage.Assets[i].Path = matches[0]
				}
			}
		}
	}
}

func resolveInDir(root, target string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	dir := filepath.Dir(target)
	var rest []string
	for {
		if _, err := os.Lstat(dir); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("cannot resolve %s", target)
		}
		rest = append([]string{filepath.Base(dir)}, rest...)
		dir = parent
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	for _, seg := range rest {
		real = filepath.Join(real, seg)
	}
	if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes destination")
	}
	return filepath.Join(real, filepath.Base(target)), nil
}

func unpackTarGz(tarPath, destDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	cleanDest := filepath.Clean(destDir)
	if resolved, err := filepath.EvalSymlinks(destDir); err == nil {
		cleanDest = resolved
	}

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		targetPath := filepath.Clean(filepath.Join(destDir, hdr.Name))
		lexDest := filepath.Clean(destDir)
		if !strings.HasPrefix(targetPath, lexDest+string(filepath.Separator)) && targetPath != lexDest {
			return fmt.Errorf("illegal file path in archive: %s", hdr.Name)
		}
		realTarget := cleanDest
		if targetPath != lexDest {
			realTarget, err = resolveInDir(cleanDest, targetPath)
			if err != nil {
				return fmt.Errorf("illegal path in archive: %s: %w", hdr.Name, err)
			}
		}
		if realTarget == cleanDest && hdr.Typeflag != tar.TypeDir {
			return fmt.Errorf("illegal non-directory entry at archive root: %s", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(realTarget, 0o755); err != nil {
				return err
			}
		case tar.TypeSymlink:
			resolved := hdr.Linkname
			if !filepath.IsAbs(resolved) {
				resolved = filepath.Join(filepath.Dir(realTarget), resolved)
			}
			resolved = filepath.Clean(resolved)
			if resolved != cleanDest && !strings.HasPrefix(resolved, cleanDest+string(filepath.Separator)) {
				return fmt.Errorf("illegal symlink in archive: %s -> %s", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(realTarget), 0o755); err != nil {
				return err
			}
			_ = os.RemoveAll(realTarget)
			if err := os.Symlink(hdr.Linkname, realTarget); err != nil {
				return err
			}
		case tar.TypeLink:
			src := filepath.Clean(filepath.Join(destDir, hdr.Linkname))
			if !strings.HasPrefix(src, cleanDest+string(filepath.Separator)) {
				return fmt.Errorf("illegal hard link in archive: %s -> %s", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(realTarget), 0o755); err != nil {
				return err
			}
			_ = os.Remove(realTarget)
			if err := os.Link(src, realTarget); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(realTarget), 0o755); err != nil {
				return err
			}
			mode := hdr.FileInfo().Mode()
			if mode == 0 {
				mode = 0o644
			}
			outF, err := os.OpenFile(realTarget, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(outF, tr); err != nil {
				outF.Close()
				return err
			}
			outF.Close()
		}
	}
	return nil
}

func unpackZip(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	cleanDest := filepath.Clean(destDir)
	for _, f := range zr.File {
		targetPath := filepath.Clean(filepath.Join(destDir, f.Name))
		if !strings.HasPrefix(targetPath, cleanDest+string(filepath.Separator)) && targetPath != cleanDest {
			return fmt.Errorf("illegal file path in zip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(targetPath, 0o755)
			continue
		}
		_ = os.MkdirAll(filepath.Dir(targetPath), 0o755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := f.Mode()
		if mode == 0 {
			mode = 0o644
		}
		outF, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(outF, rc)
		rc.Close()
		outF.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	fi, err := in.Stat()
	if err != nil {
		return err
	}

	mode := fi.Mode()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		destPath := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(destPath, info.Mode())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
				return err
			}
			return os.Symlink(link, destPath)
		}
		return copyFile(path, destPath)
	})
}

func (s *Service) materializeAsset(target string, spec AssetSpec) (string, int64, error) {
	dir, err := s.versionStagingDir(target)
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		if isNoSpace(err) {
			return "", 0, ErrDiskFull
		}
		return "", 0, err
	}
	name := spec.Name
	if spec.Glob {
		switch spec.ID {
		case "proxy":
			name = "stx-java-proxy-v3.jar"
		case "frontend":
			name = fmt.Sprintf("frontend-standalone-v%s-%s-%s.tar.gz", stxversion.Normalize(target), runtimeGOOS(), runtimeGOARCH())
		}
	}
	path := filepath.Join(dir, name)
	content := fmt.Sprintf("stx-self-upgrade-stub version=%s asset=%s created=%s\n", target, name, time.Now().UTC().Format(time.RFC3339))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		if isNoSpace(err) {
			return "", 0, ErrDiskFull
		}
		return "", 0, err
	}

	if spec.ID == "proxy" {
		_ = os.WriteFile(filepath.Join(dir, "stx-java-proxy-v2.jar"), []byte(content), 0o644)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return path, int64(len(content)), nil
	}
	return path, fi.Size(), nil
}

func isNoSpace(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no space") || strings.Contains(msg, "disk quota")
}

func (s *Service) ImportOffline(filename string, r io.Reader, simulateFailure string) (*StageState, error) {
	return s.ImportOfflineWithTarget(context.Background(), filename, r, simulateFailure, "")
}

func (s *Service) ImportOfflineWithTarget(ctx context.Context, filename string, r io.Reader, simulateFailure, requestedTarget string) (*StageState, error) {
	s.mu.Lock()
	if IsRunningInDocker() && !s.mockMode {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: Docker 容器部署无需导入宿主机离线包，请通过 'docker compose pull && docker compose up -d' 升级服务端镜像 / docker deployment does not need offline host packages; upgrade via 'docker compose pull && docker compose up -d'", ErrInvalid())
	}
	if s.stage.Status == StatusStaging || (s.task != nil && s.task.Status == StatusUpgrading) {
		s.mu.Unlock()
		return nil, ErrConcurrentUpgrade
	}
	sim := ""
	if s.allowSim {
		sim = simulateFailure
	}
	checked, updateAvailable, latest := s.checked, s.updateAvailable, s.latestVersion
	current := stxversion.Current().Version
	s.mu.Unlock()

	if strings.TrimSpace(filename) == "" {
		return nil, ErrBadOfflineImport
	}
	filename = filepath.Base(filename)
	lower := strings.ToLower(filename)
	if !isOfflineArchive(filename) {
		return nil, fmt.Errorf("%w: unsupported archive type", ErrBadOfflineImport)
	}
	if sim == CodeBadOfflineImport {
		return nil, ErrBadOfflineImport
	}
	if sim == CodeDiskFull {
		return nil, ErrDiskFull
	}

	maxSize := int64(2 << 30)
	if configured := config.GetMaxPackageSize(); configured > maxSize {
		maxSize = configured
	}
	sourcePath := ""
	if file, ok := r.(*os.File); ok {
		sourcePath = file.Name()
	}
	archivePath := sourcePath
	temporaryPath := ""
	if archivePath == "" {
		_ = os.MkdirAll(s.stagingDir, 0o755)
		tmp, err := os.CreateTemp(s.stagingDir, ".offline-import-*.tmp")
		if err != nil {
			if isNoSpace(err) {
				return nil, ErrDiskFull
			}
			return nil, err
		}
		temporaryPath = tmp.Name()
		archivePath = temporaryPath
		defer os.Remove(temporaryPath)
		written, copyErr := io.Copy(tmp, io.LimitReader(r, maxSize+1))
		closeErr := tmp.Close()
		if copyErr == nil {
			copyErr = closeErr
		}
		if written > maxSize {
			return nil, fmt.Errorf("%w: offline bundle exceeds %s limit", ErrBadOfflineImport, formatBytes(maxSize))
		}
		if copyErr != nil || written == 0 {
			return nil, fmt.Errorf("%w: %v", ErrBadOfflineImport, copyErr)
		}
	} else {
		stat, err := os.Stat(archivePath)
		if err != nil || !stat.Mode().IsRegular() || stat.Size() == 0 {
			return nil, ErrBadOfflineImport
		}
		if stat.Size() > maxSize {
			return nil, fmt.Errorf("%w: offline bundle exceeds %s limit", ErrBadOfflineImport, formatBytes(maxSize))
		}
	}

	target := strings.TrimSpace(requestedTarget)
	if target == "" {
		if inferred, err := inferArchiveVersionFile(archivePath, lower); err == nil {
			target = inferred
		}
	}
	if target == "" {
		if version := extractOfflineFilenameVersion(filename); version != "" {
			target = version
		}
	}
	if target == "" && checked && updateAvailable {
		target = latest
	}
	if err := validateTargetVersion(target); err != nil {
		return nil, err
	}
	if stxversion.Compare(current, target) >= 0 {
		return nil, ErrAlreadyLatest
	}

	dir, err := s.versionStagingDir(target)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	if s.mockMode {
		if temporaryPath != "" {
			_ = os.Remove(temporaryPath)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		assets := initialAssets()
		for i := range assets {
			path, size, err := s.materializeAsset(target, assets[i].AssetSpec)
			if err != nil {
				return nil, err
			}
			assets[i].Status = AssetReady
			assets[i].Path = path
			assets[i].Size = size
		}
		s.stage = StageState{Mode: ModeOffline, Status: StatusStaged, Progress: 100, TargetVersion: target, Assets: assets, Message: "offline import written to local cache", Cancellable: false}
		now := time.Now().UTC()
		s.task = &TaskState{ID: uuid.NewString(), Kind: "stage", Status: StatusStaged, TargetVersion: target, Cancellable: false, StartedAt: &now, CompletedAt: &now}
		cp := cloneStage(s.stage)
		return &cp, nil
	}

	startedAt := time.Now()
	destPath := filepath.Join(dir, filename)
	if filepath.Clean(archivePath) != filepath.Clean(destPath) {
		if temporaryPath == "" {
			tmp, createErr := os.CreateTemp(dir, ".offline-import-*.tmp")
			if createErr != nil {
				return nil, createErr
			}
			temporaryPath = tmp.Name()
			defer os.Remove(temporaryPath)
			if _, copyErr := io.Copy(tmp, io.LimitReader(r, maxSize+1)); copyErr != nil {
				_ = tmp.Close()
				return nil, fmt.Errorf("%w: %v", ErrBadOfflineImport, copyErr)
			}
			if closeErr := tmp.Close(); closeErr != nil {
				return nil, closeErr
			}
			archivePath = temporaryPath
		}
	}

	if strings.HasSuffix(lower, ".zip") {
		if err := unpackZip(archivePath, dir); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBadOfflineImport, err)
		}
	} else if err := unpackTarGz(archivePath, dir); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadOfflineImport, err)
	}
	if filepath.Clean(archivePath) != filepath.Clean(destPath) {
		if err := os.Rename(archivePath, destPath); err != nil {
			return nil, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshStagedAssets(dir)
	s.stage = StageState{Mode: ModeOffline, Status: StatusStaged, Progress: 100, TargetVersion: target, Assets: s.stage.Assets, Message: "offline import unpacked and verified in local cache", Cancellable: false}
	now := time.Now().UTC()
	s.task = &TaskState{ID: uuid.NewString(), Kind: "stage", Status: StatusStaged, TargetVersion: target, Cancellable: false, StartedAt: &now, CompletedAt: &now}
	cp := cloneStage(s.stage)
	logger.Info(ctx, "self-upgrade offline bundle imported", zap.String("task_id", s.task.ID), zap.String("target_version", target), zap.String("file_name", filename), zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()))
	return &cp, nil
}

func inferArchiveVersionFile(path, lowerName string) (string, error) {
	if strings.HasSuffix(lowerName, ".zip") {
		reader, err := zip.OpenReader(path)
		if err != nil {
			return "", err
		}
		defer reader.Close()
		for _, file := range reader.File {
			if !isArchiveMetadataPath(file.Name) {
				continue
			}
			base := filepath.Base(file.Name)
			if base != "VERSION" && base != "manifest.json" {
				continue
			}
			opened, openErr := file.Open()
			if openErr != nil {
				continue
			}
			content, readErr := io.ReadAll(io.LimitReader(opened, 1<<20))
			opened.Close()
			if readErr == nil {
				if version := versionFromMetadata(base, content); version != "" {
					return version, nil
				}
			}
		}
		return "", ErrInvalidRequest
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return "", nextErr
		}
		if !isArchiveMetadataPath(header.Name) {
			continue
		}
		base := filepath.Base(header.Name)
		if base != "VERSION" && base != "manifest.json" {
			continue
		}
		content, readErr := io.ReadAll(io.LimitReader(tr, 1<<20))
		if readErr == nil {
			if version := versionFromMetadata(base, content); version != "" {
				return version, nil
			}
		}
	}
	return "", ErrInvalidRequest
}

func isArchiveMetadataPath(name string) bool {
	clean := strings.Trim(filepath.ToSlash(name), "/")
	if clean == "" {
		return false
	}
	parts := strings.Split(clean, "/")
	if len(parts) > 2 || parts[0] == "." || parts[0] == ".." || (len(parts) == 2 && (parts[1] == "." || parts[1] == "..")) {
		return false
	}
	base := parts[len(parts)-1]
	return base == "VERSION" || base == "manifest.json"
}

func versionFromMetadata(name string, content []byte) string {
	if name == "VERSION" {
		value := strings.TrimSpace(string(content))
		if stxversion.ValidateReleaseVersion(value) == nil {
			return value
		}
		return ""
	}
	var payload map[string]any
	if json.Unmarshal(content, &payload) != nil {
		return ""
	}
	for _, key := range []string{"version", "target_version", "release_version"} {
		if value, ok := payload[key].(string); ok && stxversion.ValidateReleaseVersion(value) == nil {
			return stxversion.Normalize(value)
		}
	}
	return ""
}

func formatBytes(size int64) string {
	if size >= 1<<30 {
		return fmt.Sprintf("%.1f GiB", float64(size)/(1<<30))
	}
	return strconv.FormatInt(size, 10) + " bytes"
}

var offlineFilenameVersionPattern = regexp.MustCompile(`(?i)^stx-upgrade-v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z._-]+)?)-(?:linux|darwin)(?:-[0-9A-Za-z._-]+)?\.(?:tar\.gz|tgz|zip)$`)
var offlineFilenameVersionPlainPattern = regexp.MustCompile(`(?i)^stx-upgrade-v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z._-]+)?)\.(?:tar\.gz|tgz|zip)$`)

func extractOfflineFilenameVersion(filename string) string {
	for _, pattern := range []*regexp.Regexp{offlineFilenameVersionPattern, offlineFilenameVersionPlainPattern} {
		if match := pattern.FindStringSubmatch(filename); len(match) > 1 {
			return match[1]
		}
	}
	return ""
}

func scanStagedCandidates(root, currentVersion string) []StagedBundleCandidate {
	entries, err := os.ReadDir(root)
	if err != nil {
		return []StagedBundleCandidate{}
	}
	candidates := make([]StagedBundleCandidate, 0)
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if entry.IsDir() {
			if !strings.HasPrefix(entry.Name(), "v") {
				continue
			}
			subentries, readErr := os.ReadDir(path)
			if readErr != nil {
				continue
			}
			for _, sub := range subentries {
				if sub.IsDir() || sub.Type()&os.ModeSymlink != 0 || !isOfflineArchive(sub.Name()) {
					continue
				}
				if info, statErr := sub.Info(); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
					candidates = append(candidates, stagedCandidate(root, filepath.Join(path, sub.Name()), info, currentVersion))
				}
			}
			continue
		}
		if !isOfflineArchive(entry.Name()) {
			continue
		}
		if info, statErr := entry.Info(); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
			candidates = append(candidates, stagedCandidate(root, path, info, currentVersion))
		}
	}
	return candidates
}

func isOfflineArchive(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") || strings.HasSuffix(lower, ".zip")
}

func stagedCandidate(root, path string, info os.FileInfo, currentVersion string) StagedBundleCandidate {
	rel, _ := filepath.Rel(root, path)
	version := ""
	version = extractOfflineFilenameVersion(filepath.Base(path))
	valid := version != "" && stxversion.ValidateReleaseVersion(version) == nil && stxversion.Compare(currentVersion, version) < 0
	return StagedBundleCandidate{FileName: filepath.Base(path), RelativePath: filepath.ToSlash(rel), Size: info.Size(), ModTime: info.ModTime(), InferredVersion: version, ValidVersion: valid}
}

func (s *Service) ScanOfflineStage(ctx context.Context, fileName, targetVersion string) (*StageState, error) {
	candidates := scanStagedCandidates(s.stagingDir, stxversion.Current().Version)
	name := filepath.ToSlash(strings.TrimSpace(fileName))
	if name == "" {
		if len(candidates) != 1 {
			return nil, fmt.Errorf("%w: file_name is required when staged candidates are not unique", ErrInvalidRequest)
		}
		name = candidates[0].RelativePath
	}
	if strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.ContainsRune(name, '\\') {
		return nil, fmt.Errorf("%w: invalid staged file path", ErrInvalidRequest)
	}
	path := filepath.Join(s.stagingDir, filepath.FromSlash(name))
	rel, err := filepath.Rel(s.stagingDir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.Count(rel, string(filepath.Separator)) > 1 {
		return nil, fmt.Errorf("%w: staged file must be in root or one-level version directory", ErrInvalidRequest)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !isOfflineArchive(info.Name()) {
		return nil, ErrBadOfflineImport
	}
	resolvedRoot, rootErr := filepath.EvalSymlinks(s.stagingDir)
	resolvedPath, pathErr := filepath.EvalSymlinks(path)
	if rootErr != nil || pathErr != nil || resolvedPath == resolvedRoot || !strings.HasPrefix(resolvedPath, resolvedRoot+string(filepath.Separator)) {
		return nil, fmt.Errorf("%w: staged file escapes staging directory", ErrInvalidRequest)
	}
	file, err := os.Open(resolvedPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return s.ImportOfflineWithTarget(ctx, filepath.Base(path), file, "", targetVersion)
}

func (s *Service) CancelStage() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stage.Status == StatusStaging && s.cancelF != nil {
		s.cancelF()
		return nil
	}
	if s.stage.Status == StatusFailed || s.stage.Status == StatusCancelled {
		s.stage = StageState{
			Status:        StatusIdle,
			Assets:        initialAssets(),
			TargetVersion: s.latestVersion,
		}
		if s.task != nil && s.task.Kind == "stage" && s.task.Status != StatusStaging {
			s.task = nil
		}
		return nil
	}
	return fmt.Errorf("%w: nothing cancellable", ErrInvalid())
}

func (s *Service) Execute(ctx context.Context, req ExecuteRequest) (*TaskState, error) {
	s.mu.Lock()
	mode, err := req.ResolveMode()
	if err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	if !s.mockMode {
		switch currentDeploymentType() {
		case "kubernetes":
			cmd := kubernetesHelmUpgradeCmd(s.latestVersion)
			s.mu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrInvalid(), locale.Pick(ctx,
				"Kubernetes 部署的控制面由 Helm 镜像管理，请执行 "+cmd+" 升级控制面；外部虚拟机 Agent 可使用独立同步升级功能",
				"Kubernetes control plane is managed via Helm; upgrade with "+cmd+" and use standalone Agent rollout for external VMs",
			))
		case "docker":
			s.mu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrInvalid(), locale.Pick(ctx,
				"Docker 容器部署的控制面由镜像管理，请通过 docker compose pull && docker compose up -d 升级服务端镜像；外部 Agent 可使用独立同步升级功能",
				"Docker control plane is managed via container images; upgrade with docker compose pull && docker compose up -d and use standalone Agent rollout for external nodes",
			))
		}
	}
	if s.stage.Status != StatusStaged {
		s.mu.Unlock()
		return nil, ErrNotStaged
	}
	if s.task != nil && s.task.Status == StatusUpgrading {
		s.mu.Unlock()
		return nil, ErrConcurrentUpgrade
	}
	sim := ""
	if s.allowSim {
		sim = req.SimulateFailure
	}
	if sim == CodeConcurrentUpgrade {
		s.mu.Unlock()
		return nil, ErrConcurrentUpgrade
	}

	target := s.stage.TargetVersion
	if err := validateTargetVersion(target); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	now := time.Now().UTC()
	taskID := uuid.NewString()
	steps := []StepState{
		{Code: StepControlPlane, Label: locale.Pick(ctx, "控制面", "Control plane"), Status: StepPending},
		{Code: StepAgent, Label: "Agent", Status: StepPending},
		{Code: StepProxy, Label: "Proxy (stx-java-proxy-*.jar)", Status: StepPending},
		{Code: StepRestart, Label: locale.Pick(ctx, "重启 STX 进程", "Restart STX processes"), Status: StepPending},
		{Code: StepVerify, Label: locale.Pick(ctx, "版本校验", "Verify"), Status: StepPending},
	}
	task := &TaskState{
		ID:            taskID,
		Kind:          "execute",
		ExecutionMode: mode,
		StageMode:     s.stage.Mode,
		DryRun:        mode == ExecModeDryRun,
		Status:        StatusUpgrading,
		TargetVersion: target,
		CurrentStep:   StepControlPlane,
		Steps:         steps,
		Cancellable:   true,
		StartedAt:     &now,
	}
	s.task = task
	runCtx, cancel := context.WithCancel(locale.WithLocale(context.Background(), locale.FromContext(ctx)))
	s.cancelF = cancel

	cp := *task
	cp.Steps = append([]StepState(nil), task.Steps...)
	s.mu.Unlock()

	logger.Info(ctx, "self-upgrade execution queued",
		zap.String("task_id", taskID),
		zap.String("from_version", stxversion.Current().Version),
		zap.String("target_version", target),
		zap.String("mode", mode),
		zap.Bool("dry_run", mode == ExecModeDryRun),
	)

	s.taskWg.Add(1)
	go func() {
		defer s.taskWg.Done()
		s.runExecute(runCtx, taskID, target, sim, mode == ExecModeApply)
	}()
	return &cp, nil
}

func (s *Service) runExecute(ctx context.Context, taskID, target, sim string, apply bool) {
	startedAt := time.Now()
	ctx = logger.WithFields(ctx,
		zap.String("task_id", taskID),
		zap.String("target_version", target),
		zap.Bool("apply", apply),
	)
	order := []string{StepControlPlane, StepAgent, StepProxy, StepRestart, StepVerify}
	failMap := map[string]error{
		CodeStepFailControlPlane: ErrStepFailControlPlane,
		CodeStepFailAgent:        ErrStepFailAgent,
		CodeStepFailProxy:        ErrStepFailProxy,
		CodeVerifyFail:           ErrVerifyFail,
	}
	failStep := map[string]string{
		CodeStepFailControlPlane: StepControlPlane,
		CodeStepFailAgent:        StepAgent,
		CodeStepFailProxy:        StepProxy,
		CodeVerifyFail:           StepVerify,
	}

	applying := apply && !s.mockMode
	agentsTouched := false

	fail := func(code string, err error, errCode, msg string) {
		if applying && agentsTouched {
			s.rollbackUpgradedAgents(context.Background(), taskID, target)
		}
		s.failExecute(taskID, code, err, errCode, msg)
	}

	for _, code := range order {
		select {
		case <-ctx.Done():
			fail(code, ErrCancelled, CodeCancelled, "upgrade cancelled")
			return
		default:
		}

		s.mu.Lock()
		if s.task == nil || s.task.ID != taskID {
			s.mu.Unlock()
			return
		}
		s.task.CurrentStep = code
		now := time.Now().UTC()
		for i := range s.task.Steps {
			if s.task.Steps[i].Code == code {
				s.task.Steps[i].Status = StepRunning
				s.task.Steps[i].StartedAt = &now
				s.task.Steps[i].Message = "applying " + code
			}
		}

		if code == StepControlPlane {
			s.task.Cancellable = false
		}
		s.mu.Unlock()

		stepStartedAt := time.Now()
		logger.Info(ctx, "self-upgrade step started", zap.String("step", code))

		time.Sleep(220 * time.Millisecond)

		if want, ok := failStep[sim]; ok && want == code {
			fail(code, failMap[sim], sim, "simulated failure on "+code)
			return
		}

		if err := s.applyStep(target, code, apply); err != nil {
			fail(code, err, ErrorCode(err), err.Error())
			return
		}

		stepStatus, stepMsg := StepSucceeded, "ok"
		switch {
		case !apply:
			stepMsg = locale.Pick(ctx, "演练模式：未实际应用", "dry-run: nothing applied")
			switch code {
			case StepAgent:
				stepMsg = s.planAgentsDryRun(ctx, taskID, target)
			case StepRestart:
				stepMsg = s.planRestartDryRun(taskID)
			}
		case code == StepRestart && s.mockMode:
			stepMsg = locale.Pick(ctx, "模拟模式：未重启任何进程", "mock mode: no process restarted")
		case code == StepRestart:

			if err := s.beginControlPlaneRestart(taskID, target); err != nil {
				fail(code, fmt.Errorf("%w: %v", ErrVerifyFail, err), CodeVerifyFail, "control plane restart could not start: "+err.Error()+" / 无法开始重启控制面")
				return
			}
			return
		case code == StepVerify && applying:

		case code == StepAgent && !s.mockMode:
			fleet, opts := s.fleetAndOptions()
			if fleet == nil {
				stepStatus = StepPartial
				stepMsg = "control plane lib/agent refreshed only; no agent channel, worker agents were NOT upgraded / 仅更新了控制面 lib/agent，Worker Agent 未升级"
				break
			}
			agentsTouched = true
			msg, partial, err := s.rolloutAgents(ctx, taskID, target, fleet, opts)
			if err != nil {
				fail(code, err, ErrorCode(err), err.Error())
				return
			}
			stepMsg = msg
			if partial {
				stepStatus = StepPartial
			}
		case code == StepProxy && !s.mockMode:
			fleet, opts := s.fleetAndOptions()
			if fleet == nil {
				stepMsg = locale.Pick(ctx, "仅更新了控制面 lib", "control plane lib refreshed only")
				break
			}
			msg, partial := s.rolloutProxyJars(ctx, taskID, target, fleet, opts)
			stepMsg = msg
			if partial {
				stepStatus = StepPartial
			}
		}

		s.mu.Lock()
		end := time.Now().UTC()
		if s.task != nil && s.task.ID == taskID {
			for i := range s.task.Steps {
				if s.task.Steps[i].Code == code {
					s.task.Steps[i].Status = stepStatus
					s.task.Steps[i].EndedAt = &end
					s.task.Steps[i].Message = stepMsg
				}
			}
		}
		s.mu.Unlock()
		logger.Info(ctx, "self-upgrade step completed",
			zap.String("step", code),
			zap.String("status", stepStatus),
			zap.Int64("elapsed_ms", time.Since(stepStartedAt).Milliseconds()),
		)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	now := time.Now().UTC()
	s.task.Status = StatusSucceeded
	s.task.Cancellable = false
	s.task.CompletedAt = &now
	s.task.CurrentStep = ""
	if apply {

		s.updateAvailable = false
		s.latestVersion = target
	}
	switch {
	case !apply:
		s.stage.Message = locale.Pick(ctx, "演练完成：未实际应用任何变更", "dry-run completed: nothing was applied")
	case s.mockMode:
		s.stage.Message = "upgrade completed (mock dry-apply)"
	default:
		s.stage.Message = "upgrade completed successfully"
		if _, partial := summarizeAgentNodes(s.task.AgentNodes); partial && len(s.task.AgentNodes) > 0 {
			s.stage.Message = locale.Pick(ctx, "控制面已升级，部分 Agent 尚未到达目标版本", "control plane upgraded; some agents are not on the target version yet, see agent_nodes")
		}
	}
	s.cancelF = nil

	durationMs := int64(0)
	started := now
	if s.task.StartedAt != nil {
		started = *s.task.StartedAt
		durationMs = now.Sub(started).Milliseconds()
	}
	depType := currentDeploymentType()
	mode := s.task.StageMode
	if mode == "" {
		mode = s.stage.Mode
	}
	if mode == "" {
		mode = ModeOnline
	}
	rec := UpgradeHistoryRecord{
		ID:             s.task.ID,
		StartedAt:      started,
		CompletedAt:    now,
		DurationMs:     durationMs,
		FromVersion:    stxversion.Current().Version,
		TargetVersion:  target,
		Mode:           mode,
		DeploymentType: depType,
		Status:         StatusSucceeded,
		ExecutionMode:  s.task.ExecutionMode,
		DryRun:         s.task.DryRun,
		Restarts:       s.task.Restarts,
		Steps:          s.task.Steps,
		AgentNodes:     s.task.AgentNodes,
	}
	s.recordHistoryLocked(rec)
	logger.Info(ctx, "self-upgrade execution succeeded",
		zap.String("execution_mode", s.task.ExecutionMode),
		zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
	)
}

func (s *Service) applyStep(target, code string, apply bool) error {
	dir, err := s.versionStagingDir(target)
	if err != nil {
		return err
	}
	switch code {
	case StepControlPlane:
		if IsRunningInDocker() {

			return nil
		}
		newBin := filepath.Join(dir, "stx")
		if _, err := os.Stat(newBin); err != nil {
			matches, _ := filepath.Glob(filepath.Join(dir, "stx-*"))
			if len(matches) > 0 {
				newBin = matches[0]
			} else {
				return fmt.Errorf("%w: control plane package missing", ErrStepFailControlPlane)
			}
		}
		if apply && !s.mockMode {
			execPath := restartExecutable()
			bakPath := execPath + ".bak"
			_ = os.Remove(bakPath)
			_ = os.Rename(execPath, bakPath)
			if err := copyFile(newBin, execPath); err != nil {
				_ = os.Rename(bakPath, execPath)
				return fmt.Errorf("%w: failed to replace binary: %v", ErrStepFailControlPlane, err)
			}
			_ = os.Chmod(execPath, 0o755)

			if err := applyStagedBinScripts(dir, filepath.Dir(execPath)); err != nil {
				return fmt.Errorf("%w: failed to refresh bin scripts: %v", ErrStepFailControlPlane, err)
			}
		}
	case StepAgent:
		agentSrcDir := filepath.Join(dir, "lib", "agent")
		agentDstDir := "./lib/agent"
		if apply && !s.mockMode {

			agentDstDir = s.cpAgentLibDir()
			if err := os.MkdirAll(agentDstDir, 0o755); err != nil {
				return fmt.Errorf("%w: create %s: %v", ErrStepFailAgent, agentDstDir, err)
			}
			var sources []string
			if entries, err := os.ReadDir(agentSrcDir); err == nil && len(entries) > 0 {
				for _, entry := range entries {
					if !entry.IsDir() {
						sources = append(sources, filepath.Join(agentSrcDir, entry.Name()))
					}
				}
			} else {
				sources, _ = filepath.Glob(filepath.Join(dir, "stx-agent-*"))
			}
			if len(sources) == 0 {
				return fmt.Errorf("%w: upgrade package contains no agent binary", ErrStepFailAgent)
			}
			for _, src := range sources {
				dst := filepath.Join(agentDstDir, filepath.Base(src))
				if err := copyFile(src, dst+".new"); err != nil {
					_ = os.Remove(dst + ".new")
					return fmt.Errorf("%w: copy %s: %v", ErrStepFailAgent, filepath.Base(src), err)
				}
				_ = os.Chmod(dst+".new", 0o755)
				if err := os.Rename(dst+".new", dst); err != nil {
					return fmt.Errorf("%w: install %s: %v", ErrStepFailAgent, filepath.Base(src), err)
				}
			}
		}
	case StepProxy:
		proxyDstDir := "./lib"
		if apply && !s.mockMode {
			_ = os.MkdirAll(proxyDstDir, 0o755)
			matches, _ := filepath.Glob(filepath.Join(dir, "lib", "stx-java-proxy-*.jar"))
			if len(matches) == 0 {
				matches, _ = filepath.Glob(filepath.Join(dir, "stx-java-proxy-*.jar"))
			}
			for _, m := range matches {
				_ = copyFile(m, filepath.Join(proxyDstDir, filepath.Base(m)))
			}
			previewMatches, _ := filepath.Glob(filepath.Join(dir, "lib", "stx-preview-sink*.jar"))
			if len(previewMatches) == 0 {
				previewMatches, _ = filepath.Glob(filepath.Join(dir, "stx-preview-sink*.jar"))
			}
			for _, m := range previewMatches {
				_ = copyFile(m, filepath.Join(proxyDstDir, filepath.Base(m)))
			}
			proxySh := filepath.Join(dir, "scripts", "stx-java-proxy.sh")
			if _, err := os.Stat(proxySh); err == nil {
				_ = os.MkdirAll("./scripts", 0o755)
				_ = copyFile(proxySh, "./scripts/stx-java-proxy.sh")
				_ = os.Chmod("./scripts/stx-java-proxy.sh", 0o755)
			}
		}
	case StepVerify:

		info := stxversion.Current()
		if info.Version == "" {
			return ErrVerifyFail
		}
	}
	return nil
}

func applyStagedBinScripts(stagingDir, installDir string) error {
	staged := filepath.Join(stagingDir, "bin")
	entries, err := os.ReadDir(staged)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	binDir := filepath.Join(installDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		content, err := os.ReadFile(filepath.Join(staged, entry.Name()))
		if err != nil {
			return err
		}
		if _, _, err := install.InstallScriptIfChanged(binDir, entry.Name(), content, time.Now()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) CancelTask(taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return fmt.Errorf("%w: task not found", ErrInvalid())
	}
	if !s.task.Cancellable || s.cancelF == nil {
		return fmt.Errorf("%w: task is not cancellable", ErrInvalid())
	}
	s.cancelF()
	return nil
}

func (s *Service) GetTask(taskID string) (*TaskState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return nil, fmt.Errorf("%w: task not found", ErrInvalid())
	}
	cp := *s.task
	cp.Steps = append([]StepState(nil), s.task.Steps...)
	cp.AgentNodes = append([]AgentNodeUpgrade(nil), s.task.AgentNodes...)
	return &cp, nil
}

func (s *Service) StageSnapshot() StageState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneStage(s.stage)
}

func (s *Service) failStage(taskID string, err error, code, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	now := time.Now().UTC()
	assetStatus := AssetFailed
	if code == CodeCancelled {
		assetStatus = AssetPending
	}
	for i := range s.stage.Assets {
		if s.stage.Assets[i].Status == AssetLoading {
			s.stage.Assets[i].Status = assetStatus
			if assetStatus == AssetFailed && s.stage.Assets[i].Message == "" {
				s.stage.Assets[i].Message = msg
			}
		}
	}
	s.stage.Status = StatusFailed
	s.stage.ErrorCode = code
	s.stage.Message = msg
	s.stage.Cancellable = false
	s.task.Status = StatusFailed
	s.task.ErrorCode = code
	s.task.FailureReason = msg
	s.task.Cancellable = false
	s.task.CompletedAt = &now
	s.cancelF = nil
	logger.Error(context.Background(), "self-upgrade staging failed",
		zap.String("task_id", taskID),
		zap.String("target_version", s.stage.TargetVersion),
		zap.String("error_code", code),
		zap.String("reason", msg),
		zap.Error(err),
	)
}

func (s *Service) failExecute(taskID, step string, err error, code, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	now := time.Now().UTC()
	s.task.Status = StatusFailed
	s.task.FailureStep = step
	s.task.FailureReason = msg
	s.task.ErrorCode = code
	s.task.Cancellable = false
	s.task.CompletedAt = &now
	for i := range s.task.Steps {
		if s.task.Steps[i].Code == step {
			s.task.Steps[i].Status = StepFailed
			s.task.Steps[i].Error = msg
			s.task.Steps[i].EndedAt = &now
		}
	}
	s.cancelF = nil

	rolledBack := s.rollbackLocked(s.task.TargetVersion, step)
	status := StatusFailed
	if rolledBack {
		status = "rolled_back"
	}

	durationMs := int64(0)
	started := now
	if s.task.StartedAt != nil {
		started = *s.task.StartedAt
		durationMs = now.Sub(started).Milliseconds()
	}
	depType := currentDeploymentType()
	mode := s.task.StageMode
	if mode == "" {
		mode = s.stage.Mode
	}
	if mode == "" {
		mode = ModeOnline
	}
	rec := UpgradeHistoryRecord{
		ID:             s.task.ID,
		StartedAt:      started,
		CompletedAt:    now,
		DurationMs:     durationMs,
		FromVersion:    stxversion.Current().Version,
		TargetVersion:  s.task.TargetVersion,
		Mode:           mode,
		DeploymentType: depType,
		Status:         status,
		FailureStep:    step,
		FailureReason:  msg,
		ErrorCode:      code,
		ExecutionMode:  s.task.ExecutionMode,
		DryRun:         s.task.DryRun,
		Restarts:       s.task.Restarts,
		Steps:          s.task.Steps,
		AgentNodes:     s.task.AgentNodes,
	}
	s.recordHistoryLocked(rec)
	logger.Error(context.Background(), "self-upgrade execution failed",
		zap.String("task_id", taskID),
		zap.String("target_version", s.task.TargetVersion),
		zap.String("failure_step", step),
		zap.String("error_code", code),
		zap.String("status", status),
		zap.Bool("rolled_back", rolledBack),
		zap.String("reason", msg),
		zap.Int64("elapsed_ms", durationMs),
		zap.Error(err),
	)
}

func (s *Service) ListHistory() []UpgradeHistoryRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadHistoryLocked()
}

func (s *Service) loadHistoryLocked() []UpgradeHistoryRecord {
	if s.historyPath == "" {
		return []UpgradeHistoryRecord{}
	}
	data, err := os.ReadFile(s.historyPath)
	if err != nil {
		return []UpgradeHistoryRecord{}
	}
	var list []UpgradeHistoryRecord
	if err := json.Unmarshal(data, &list); err != nil {
		return []UpgradeHistoryRecord{}
	}
	return list
}

func (s *Service) recordHistoryLocked(rec UpgradeHistoryRecord) {
	if s.historyPath == "" {
		return
	}
	list := s.loadHistoryLocked()

	list = append([]UpgradeHistoryRecord{rec}, list...)
	if len(list) > 50 {
		list = list[:50]
	}
	s.saveHistoryLocked(list)
}

func (s *Service) saveHistoryLocked(list []UpgradeHistoryRecord) {
	if s.historyPath == "" {
		return
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err == nil {
		_ = os.WriteFile(s.historyPath, data, 0o644)
	}
}

func (s *Service) rollbackLocked(target, failedStep string) bool {
	if s.mockMode {
		return failedStep == StepControlPlane || failedStep == StepAgent || failedStep == StepProxy || failedStep == StepVerify
	}
	execPath := restartExecutable()
	bakPath := execPath + ".bak"
	if fi, err := os.Stat(bakPath); err == nil && fi.Size() > 0 {
		_ = os.Rename(bakPath, execPath)
		_ = os.Chmod(execPath, 0o755)
		return true
	}
	return false
}

func (s *Service) beginExclusive(op string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task != nil && (s.task.Status == StatusStaging || s.task.Status == StatusUpgrading) {
		return ErrConcurrentUpgrade
	}
	_ = op
	return nil
}

func (s *Service) endExclusive() {}

func cloneStage(in StageState) StageState {
	out := in
	if in.Assets != nil {
		out.Assets = append([]AssetState(nil), in.Assets...)
	}
	return out
}

func validateTargetVersion(v string) error {
	if err := stxversion.ValidateReleaseVersion(v); err != nil {
		return fmt.Errorf("%w: invalid target_version: %v", ErrInvalidRequest, err)
	}
	return nil
}

func (s *Service) versionStagingDir(target string) (string, error) {
	if err := validateTargetVersion(target); err != nil {
		return "", err
	}
	base := filepath.Clean(s.stagingDir)
	dir := filepath.Join(base, "v"+stxversion.Normalize(target))
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsRune(rel, filepath.Separator) {
		return "", fmt.Errorf("%w: invalid target_version: staging path escapes staging directory", ErrInvalidRequest)
	}
	return dir, nil
}

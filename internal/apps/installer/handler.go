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

package installer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/javaruntime"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

type ListPackagesResponse struct {
	ErrorMsg string             `json:"error_msg"`
	Data     *AvailableVersions `json:"data"`
}

// @Tags packages
// @Produce json
// @Success 200 {object} ListPackagesResponse
// @Router /api/v1/packages [get]
func (h *Handler) ListPackages(c *gin.Context) {
	versions, err := h.service.ListAvailableVersions(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListPackagesResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListPackagesResponse{Data: versions})
}

type GetPackageInfoResponse struct {
	ErrorMsg string       `json:"error_msg"`
	Data     *PackageInfo `json:"data"`
}

type RefreshVersionsResponse struct {
	ErrorMsg string   `json:"error_msg"`
	Data     []string `json:"data"`
}

// @Tags packages
// @Produce json
// @Success 200 {object} RefreshVersionsResponse
// @Router /api/v1/packages/versions/refresh [post]
func (h *Handler) RefreshVersions(c *gin.Context) {
	versions, err := h.service.RefreshVersions(c.Request.Context())
	if err != nil {
		logger.WarnF(c.Request.Context(), "[Installer] 刷新版本列表失败，使用备用列表: %v", err)
		c.JSON(http.StatusOK, RefreshVersionsResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), "无法从 Apache Archive 获取版本列表，使用备用列表", "Failed to fetch from Apache Archive, using fallback list"),
			Data:     versions,
		})
		return
	}

	logger.InfoF(c.Request.Context(), "[Installer] 刷新版本列表成功，共 %d 个版本", len(versions))
	c.JSON(http.StatusOK, RefreshVersionsResponse{Data: versions})
}

// @Tags packages
// @Produce json
// @Param version path string true "版本号"
// @Success 200 {object} GetPackageInfoResponse
// @Router /api/v1/packages/{version} [get]
func (h *Handler) GetPackageInfo(c *gin.Context) {
	version := c.Param("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, GetPackageInfoResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}

	info, err := h.service.GetPackageInfo(c.Request.Context(), version)
	if err != nil {
		c.JSON(http.StatusNotFound, GetPackageInfoResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetPackageInfoResponse{Data: info})
}

type UploadPackageResponse struct {
	ErrorMsg string       `json:"error_msg"`
	Data     *PackageInfo `json:"data"`
}

type UploadChunkResponse struct {
	ErrorMsg string                    `json:"error_msg"`
	Data     *PackageChunkUploadResult `json:"data"`
}

// @Tags packages
// @Accept multipart/form-data
// @Produce json
// @Param file formData file true "安装包文件"
// @Param source_file formData file false "同版本源码包文件"
// @Param version formData string true "版本号"
// @Success 200 {object} UploadPackageResponse
// @Router /api/v1/packages/upload [post]
func (h *Handler) UploadPackage(c *gin.Context) {
	version := c.PostForm("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, UploadPackageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}

	file, err := c.FormFile("file")
	if err != nil {
		statusCode := http.StatusBadRequest
		message := locale.Pick(c.Request.Context(), "文件上传失败", "File upload failed: ") + err.Error()
		if errors.Is(err, io.ErrUnexpectedEOF) ||
			strings.Contains(err.Error(), "unexpected EOF") ||
			strings.Contains(strings.ToLower(err.Error()), "request body too large") {
			statusCode = http.StatusRequestEntityTooLarge
			message = locale.Pick(c.Request.Context(), "上传内容被中断或超过网关限制（可能是 Cloudflare/Nginx 上传大小限制）", "Upload interrupted or blocked by upstream size limit")
		}
		c.JSON(statusCode, UploadPackageResponse{ErrorMsg: message})
		return
	}
	sourceFile, sourceFileErr := c.FormFile("source_file")
	if sourceFileErr != nil && !errors.Is(sourceFileErr, http.ErrMissingFile) {
		c.JSON(http.StatusBadRequest, UploadPackageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "源码包上传失败", "Source upload failed: ") + sourceFileErr.Error()})
		return
	}

	maxPackageSize := config.GetMaxPackageSize()
	if maxPackageSize > 0 && file.Size > maxPackageSize {
		c.JSON(http.StatusRequestEntityTooLarge, UploadPackageResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), fmt.Sprintf("安装包超过配置上限（%.2f MB > %.2f MB）", float64(file.Size)/1024.0/1024.0, float64(maxPackageSize)/1024.0/1024.0), "Package exceeds configured max size"),
		})
		return
	}
	if sourceFile != nil && maxPackageSize > 0 && sourceFile.Size > maxPackageSize {
		c.JSON(http.StatusRequestEntityTooLarge, UploadPackageResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), fmt.Sprintf("源码包超过配置上限（%.2f MB > %.2f MB）", float64(sourceFile.Size)/1024.0/1024.0, float64(maxPackageSize)/1024.0/1024.0), "Source package exceeds configured max size"),
		})
		return
	}

	metadata := executionapp.MetadataFromGin(c)
	fileSHA256, err := hashMultipartFile(file)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	sourceSHA256 := ""
	if sourceFile != nil {
		sourceSHA256, err = hashMultipartFile(sourceFile)
		if err != nil {
			h.writePackageError(c, err)
			return
		}
	}
	requestHash, err := executionapp.HashRequest(struct {
		Version          string `json:"version"`
		FileName         string `json:"file_name"`
		FileSize         int64  `json:"file_size"`
		FileSHA256       string `json:"file_sha256"`
		SourceFileName   string `json:"source_file_name,omitempty"`
		SourceFileSize   int64  `json:"source_file_size,omitempty"`
		SourceFileSHA256 string `json:"source_file_sha256,omitempty"`
	}{
		Version: strings.TrimSpace(version), FileName: file.Filename, FileSize: file.Size, FileSHA256: fileSHA256,
		SourceFileName: multipartFileName(sourceFile), SourceFileSize: multipartFileSize(sourceFile), SourceFileSHA256: sourceSHA256,
	})
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	info, err := h.service.UploadPackageBundleWithExecution(c.Request.Context(), currentInstallerActor(c), version, file, sourceFile, installerExecutionRequest(metadata, requestHash))
	if err != nil {
		h.writePackageError(c, err)
		return
	}

	logger.InfoF(c.Request.Context(), "[Installer] 上传安装包成功: %s", version)
	c.JSON(http.StatusOK, UploadPackageResponse{Data: info})
}

// @Tags packages
// @Accept multipart/form-data
// @Produce json
// @Param version path string true "版本号"
// @Param source_file formData file true "源码包文件"
// @Success 200 {object} UploadPackageResponse
// @Router /api/v1/packages/{version}/source/upload [post]
func (h *Handler) UploadSourcePackage(c *gin.Context) {
	version := strings.TrimSpace(c.Param("version"))
	file, err := c.FormFile("source_file")
	if version == "" || err != nil {
		c.JSON(http.StatusBadRequest, UploadPackageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号和源码包不能为空", "Version and source file are required")})
		return
	}
	maxPackageSize := config.GetMaxPackageSize()
	if maxPackageSize > 0 && file.Size > maxPackageSize {
		c.JSON(http.StatusRequestEntityTooLarge, UploadPackageResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), fmt.Sprintf("源码包超过配置上限（%.2f MB > %.2f MB）", float64(file.Size)/1024.0/1024.0, float64(maxPackageSize)/1024.0/1024.0), "Source package exceeds configured max size"),
		})
		return
	}
	fileSHA256, err := hashMultipartFile(file)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	requestHash, err := executionapp.HashRequest(struct {
		Version    string `json:"version"`
		FileName   string `json:"file_name"`
		FileSize   int64  `json:"file_size"`
		FileSHA256 string `json:"file_sha256"`
	}{version, file.Filename, file.Size, fileSHA256})
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	metadata := executionapp.MetadataFromGin(c)
	info, err := h.service.UploadSourcePackageWithExecution(c.Request.Context(), currentInstallerActor(c), version, file, installerExecutionRequest(metadata, requestHash))
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.JSON(http.StatusOK, UploadPackageResponse{Data: info})
}

// @Tags packages
// @Accept json
// @Produce json
// @Param version path string true "版本号"
// @Param request body SourceFetchRequest true "源码下载请求"
// @Success 200 {object} UploadPackageResponse
// @Router /api/v1/packages/{version}/source/fetch [post]
func (h *Handler) FetchSourcePackage(c *gin.Context) {
	version := strings.TrimSpace(c.Param("version"))
	var request SourceFetchRequest
	if err := c.ShouldBindJSON(&request); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, UploadPackageResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	metadata := executionapp.MetadataFromGin(c)
	requestHash, err := executionapp.HashRequest(struct {
		Version string       `json:"version"`
		Mirror  MirrorSource `json:"mirror"`
	}{version, request.Mirror})
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	info, err := h.service.FetchSourcePackageWithExecution(c.Request.Context(), currentInstallerActor(c), version, request.Mirror, installerExecutionRequest(metadata, requestHash))
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.JSON(http.StatusOK, UploadPackageResponse{Data: info})
}

// @Tags packages
// @Produce application/gzip
// @Param version path string true "版本号"
// @Success 200 {file} binary
// @Router /api/v1/packages/{version}/source/download [get]
func (h *Handler) DownloadSourcePackage(c *gin.Context) {
	version := strings.TrimSpace(c.Param("version"))
	path, err := h.service.SourcePackagePath(version)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.FileAttachment(path, sourcePackageFileName(version))
}

// @Tags packages
// @Accept multipart/form-data
// @Produce json
// @Param file formData file true "分片文件"
// @Param version formData string true "版本号"
// @Param upload_id formData string true "上传会话 ID"
// @Param chunk_index formData int true "分片索引（从 0 开始）"
// @Param total_chunks formData int true "总分片数"
// @Param total_size formData int true "原始文件总大小（字节）"
// @Param file_name formData string false "原始文件名"
// @Success 200 {object} UploadChunkResponse
// @Router /api/v1/packages/upload/chunk [post]
func (h *Handler) UploadPackageChunk(c *gin.Context) {
	version := strings.TrimSpace(c.PostForm("version"))
	uploadID := strings.TrimSpace(c.PostForm("upload_id"))
	fileName := strings.TrimSpace(c.PostForm("file_name"))
	chunkIndexStr := strings.TrimSpace(c.PostForm("chunk_index"))
	totalChunksStr := strings.TrimSpace(c.PostForm("total_chunks"))
	totalSizeStr := strings.TrimSpace(c.PostForm("total_size"))

	if version == "" {
		c.JSON(http.StatusBadRequest, UploadChunkResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}
	if uploadID == "" {
		c.JSON(http.StatusBadRequest, UploadChunkResponse{ErrorMsg: locale.Pick(c.Request.Context(), "上传会话 ID 不能为空", "upload_id is required")})
		return
	}
	if chunkIndexStr == "" || totalChunksStr == "" || totalSizeStr == "" {
		c.JSON(http.StatusBadRequest, UploadChunkResponse{ErrorMsg: locale.Pick(c.Request.Context(), "缺少分片元数据", "missing chunk metadata")})
		return
	}

	chunkIndex, err := strconv.Atoi(chunkIndexStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, UploadChunkResponse{ErrorMsg: locale.Pick(c.Request.Context(), "chunk_index 必须为整数", "chunk_index must be an integer")})
		return
	}
	totalChunks, err := strconv.Atoi(totalChunksStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, UploadChunkResponse{ErrorMsg: locale.Pick(c.Request.Context(), "total_chunks 必须为整数", "total_chunks must be an integer")})
		return
	}
	totalSize, err := strconv.ParseInt(totalSizeStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, UploadChunkResponse{ErrorMsg: locale.Pick(c.Request.Context(), "total_size 必须为整数", "total_size must be an integer")})
		return
	}

	file, err := c.FormFile("file")
	if err != nil {
		statusCode := http.StatusBadRequest
		message := locale.Pick(c.Request.Context(), "分片上传失败", "Chunk upload failed: ") + err.Error()
		if errors.Is(err, io.ErrUnexpectedEOF) ||
			strings.Contains(err.Error(), "unexpected EOF") ||
			strings.Contains(strings.ToLower(err.Error()), "request body too large") {
			statusCode = http.StatusRequestEntityTooLarge
			message = locale.Pick(c.Request.Context(), "上传内容被中断或超过网关限制（可能是 Cloudflare/Nginx 上传大小限制）", "Upload interrupted or blocked by upstream size limit")
		}
		c.JSON(statusCode, UploadChunkResponse{ErrorMsg: message})
		return
	}

	uploadRequest := &PackageChunkUploadRequest{
		Version:     version,
		UploadID:    uploadID,
		ChunkIndex:  chunkIndex,
		TotalChunks: totalChunks,
		TotalSize:   totalSize,
		FileName:    fileName,
	}
	metadata := executionapp.MetadataFromGin(c)
	fileSHA256, err := hashMultipartFile(file)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	requestHash, err := executionapp.HashRequest(struct {
		Version     string `json:"version"`
		UploadID    string `json:"upload_id"`
		ChunkIndex  int    `json:"chunk_index"`
		TotalChunks int    `json:"total_chunks"`
		TotalSize   int64  `json:"total_size"`
		FileName    string `json:"file_name"`
		ChunkSize   int64  `json:"chunk_size"`
		ChunkSHA256 string `json:"chunk_sha256"`
	}{version, uploadID, chunkIndex, totalChunks, totalSize, fileName, file.Size, fileSHA256})
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	result, err := h.service.UploadPackageChunkWithExecution(c.Request.Context(), currentInstallerActor(c), uploadRequest, file, installerExecutionRequest(metadata, requestHash))
	if err != nil {
		h.writePackageError(c, err)
		return
	}

	c.JSON(http.StatusOK, UploadChunkResponse{Data: result})
}

type DeletePackageResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

// @Tags packages
// @Produce json
// @Param version path string true "版本号"
// @Success 200 {object} DeletePackageResponse
// @Router /api/v1/packages/{version} [delete]
func (h *Handler) DeletePackage(c *gin.Context) {
	version := c.Param("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, DeletePackageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}

	metadata := executionapp.MetadataFromGin(c)
	requestHash := executionapp.HashString(strings.TrimSpace(version))
	if err := h.service.DeletePackageWithExecution(c.Request.Context(), currentInstallerActor(c), version, installerExecutionRequest(metadata, requestHash)); err != nil {
		h.writePackageError(c, err)
		return
	}

	logger.InfoF(c.Request.Context(), "[Installer] 删除安装包成功: %s", version)
	c.JSON(http.StatusOK, DeletePackageResponse{})
}

type DownloadResponse struct {
	ErrorMsg string        `json:"error_msg"`
	Data     *DownloadTask `json:"data"`
}

type DownloadListResponse struct {
	ErrorMsg string          `json:"error_msg"`
	Data     []*DownloadTask `json:"data"`
}

// @Tags packages
// @Accept json
// @Produce json
// @Param request body DownloadRequest true "下载请求"
// @Success 200 {object} DownloadResponse
// @Router /api/v1/packages/download [post]
func (h *Handler) StartDownload(c *gin.Context) {
	var req DownloadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, DownloadResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	metadata := executionapp.MetadataFromGin(c)
	requestHash, err := executionapp.HashRequest(req)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	task, err := h.service.StartDownloadWithExecution(c.Request.Context(), currentInstallerActor(c), &req, installerExecutionRequest(metadata, requestHash))
	if err != nil {
		if errors.Is(err, ErrDownloadInProgress) {
			mirror := string(req.Mirror)
			if mirror == "" && task != nil {
				mirror = string(task.Mirror)
			}
			logger.Warn(c.Request.Context(), "package download already in progress",
				zap.String("version", req.Version),
				zap.String("mirror", mirror),
			)
			c.JSON(http.StatusOK, DownloadResponse{Data: task, ErrorMsg: locale.Pick(c.Request.Context(), "下载已在进行中", "Download already in progress")})
			return
		}
		if errors.Is(err, ErrInvalidPackageVersion) {
			c.JSON(http.StatusBadRequest, DownloadResponse{ErrorMsg: err.Error()})
			return
		}
		h.writePackageError(c, err)
		return
	}

	logger.InfoF(c.Request.Context(), "[Installer] 开始下载安装包: %s from %s", req.Version, req.Mirror)
	c.JSON(http.StatusOK, DownloadResponse{Data: task})
}

// @Tags packages
// @Produce json
// @Param version path string true "版本号"
// @Success 200 {object} DownloadResponse
// @Router /api/v1/packages/download/{version} [get]
func (h *Handler) GetDownloadStatus(c *gin.Context) {
	version := c.Param("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, DownloadResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}

	task, err := h.service.GetDownloadStatusForActor(c.Request.Context(), currentInstallerActor(c), version)
	if err != nil {
		h.writePackageError(c, err)
		return
	}

	c.JSON(http.StatusOK, DownloadResponse{Data: task})
}

// @Tags packages
// @Produce json
// @Param version path string true "版本号"
// @Success 200 {object} DownloadResponse
// @Router /api/v1/packages/download/{version}/cancel [post]
func (h *Handler) CancelDownload(c *gin.Context) {
	version := c.Param("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, DownloadResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}

	metadata := executionapp.MetadataFromGin(c)
	requestHash := executionapp.HashString(strings.TrimSpace(version))
	task, err := h.service.CancelDownloadWithExecution(c.Request.Context(), currentInstallerActor(c), version, installerExecutionRequest(metadata, requestHash))
	if err != nil {
		h.writePackageError(c, err)
		return
	}

	logger.InfoF(c.Request.Context(), "[Installer] 取消下载: %s", version)
	c.JSON(http.StatusOK, DownloadResponse{Data: task})
}

// @Tags packages
// @Produce json
// @Success 200 {object} DownloadListResponse
// @Router /api/v1/packages/downloads [get]
func (h *Handler) ListDownloads(c *gin.Context) {
	tasks := h.service.ListDownloadsForActor(c.Request.Context(), currentInstallerActor(c))
	c.JSON(http.StatusOK, DownloadListResponse{Data: tasks})
}

func installerExecutionRequest(metadata executionapp.RequestMetadata, requestHash string) ExecutionRequest {
	return ExecutionRequest{
		RequestID:      metadata.RequestID,
		IdempotencyKey: metadata.IdempotencyKey,
		RequestHash:    requestHash,
		Confirmed:      metadata.Confirmed,
		ConfirmationID: metadata.ConfirmationID,
		ClientType:     metadata.ClientType,
	}
}

func currentInstallerActor(c *gin.Context) executionapp.Actor {
	user := auth.GetUserFromContext(c)
	if user == nil {
		return executionapp.Actor{}
	}
	return executionapp.Actor{UserID: user.ID, IsAdmin: user.IsAdmin}
}

func hashMultipartFile(file *multipart.FileHeader) (string, error) {
	if file == nil {
		return "", ErrInvalidPackageFile
	}
	reader, err := file.Open()
	if err != nil {
		return "", fmt.Errorf("%w: cannot open uploaded content", ErrInvalidPackageFile)
	}
	defer reader.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, reader); err != nil {
		return "", fmt.Errorf("%w: cannot hash uploaded content", ErrInvalidPackageFile)
	}
	return fmt.Sprintf("%x", hasher.Sum(nil)), nil
}

func (h *Handler) writePackageError(c *gin.Context, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, ErrInvalidPackageVersion), errors.Is(err, ErrInvalidPackageFile), errors.Is(err, ErrInvalidPackagePath),
		errors.Is(err, ErrInvalidUploadID), errors.Is(err, ErrInvalidChunkIndex),
		errors.Is(err, ErrOfflineBundleInvalid), errors.Is(err, ErrOfflineBundlePackageMissing):
		status, code = http.StatusBadRequest, "invalid_package_request"
	case errors.Is(err, ErrPackageTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "package_too_large"
	case errors.Is(err, ErrPackageNotFound), errors.Is(err, ErrSourcePackageNotFound), errors.Is(err, ErrDownloadNotFound),
		errors.Is(err, ErrOfflineBundleNotFound):
		status, code = http.StatusNotFound, "package_not_found"
	case errors.Is(err, ErrInvalidSourcePackage):
		status, code = http.StatusBadRequest, "invalid_source_package"
	case errors.Is(err, ErrChunkOutOfOrder), errors.Is(err, ErrPackageAlreadyExists), errors.Is(err, ErrDownloadInProgress),
		errors.Is(err, executionapp.ErrIdempotencyConflict), errors.Is(err, executionapp.ErrConcurrentUpdate):
		status, code = http.StatusConflict, executionapp.ErrorCodeIdempotencyConflict
	case errors.Is(err, executionapp.ErrPermissionDenied), errors.Is(err, executionapp.ErrAdminRequired):
		status, code = http.StatusForbidden, executionapp.ErrorCodePermissionDenied
	case errors.Is(err, executionapp.ErrIdempotencyKeyMissing):
		status, code = http.StatusBadRequest, executionapp.ErrorCodeIdempotencyRequired
	case errors.Is(err, executionapp.ErrExplicitConfirmNeeded):
		status, code = http.StatusPreconditionRequired, executionapp.ErrorCodeConfirmationRequired
	case errors.Is(err, executionapp.ErrConfirmationInvalid):
		status, code = http.StatusConflict, executionapp.ErrorCodeConfirmationInvalid
	case errors.Is(err, executionapp.ErrNotCancellable), errors.Is(err, executionapp.ErrProviderNotRegistered):
		status, code = http.StatusConflict, executionapp.ErrorCodeNotCancellable
	}
	var confirmationErr *executionapp.ConfirmationRequiredError
	if errors.As(err, &confirmationErr) {
		c.JSON(http.StatusPreconditionRequired, gin.H{
			"error_code": executionapp.ErrorCodeConfirmationRequired,
			"error_msg":  confirmationErr.Error(),
			"data": gin.H{
				"confirmation_required": true,
				"confirmation_id":       confirmationErr.ConfirmationID,
				"risk_level":            confirmationErr.RiskLevel,
				"impact":                confirmationErr.Impact,
				"expires_at":            confirmationErr.ExpiresAt,
			},
		})
		return
	}
	c.JSON(status, gin.H{"error_code": code, "error_msg": err.Error(), "data": nil})
}

func multipartFileName(file *multipart.FileHeader) string {
	if file == nil {
		return ""
	}
	return file.Filename
}

func multipartFileSize(file *multipart.FileHeader) int64 {
	if file == nil {
		return 0
	}
	return file.Size
}

type PrecheckRequest struct {
	ClusterID      uint   `json:"cluster_id,omitempty"`
	MinMemoryMB    int64  `json:"min_memory_mb"`
	MinCPUCores    int    `json:"min_cpu_cores"`
	MinDiskSpaceMB int64  `json:"min_disk_space_mb"`
	InstallDir     string `json:"install_dir"`
	Ports          []int  `json:"ports"`
	JavaHome       string `json:"java_home"`
	TargetVersion  string `json:"target_version,omitempty"`
}

type PrecheckResponse struct {
	ErrorMsg string          `json:"error_msg"`
	Data     *PrecheckResult `json:"data"`
}

type RuntimeStorageValidationResponse struct {
	ErrorMsg string                          `json:"error_msg"`
	Data     *RuntimeStorageValidationResult `json:"data"`
}

// @Tags installation
// @Accept json
// @Produce json
// @Param id path int true "主机ID"
// @Param request body PrecheckRequest false "预检查参数"
// @Success 200 {object} PrecheckResponse
// @Router /api/v1/hosts/{id}/precheck [post]

type ListJavaRuntimesResponse struct {
	ErrorMsg string                  `json:"error_msg"`
	Data     []javaruntime.Candidate `json:"data"`
}

// @Tags installation
// @Produce json
// @Param id path int true "主机ID"
// @Success 200 {object} ListJavaRuntimesResponse
// @Router /api/v1/hosts/{id}/java-runtimes [get]
func (h *Handler) ListJavaRuntimes(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ListJavaRuntimesResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}
	list, err := h.service.ListJavaRuntimes(c.Request.Context(), uint(hostID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListJavaRuntimesResponse{ErrorMsg: err.Error()})
		return
	}
	if list == nil {
		list = []javaruntime.Candidate{}
	}
	c.JSON(http.StatusOK, ListJavaRuntimesResponse{Data: list})
}

func (h *Handler) RunPrecheck(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, PrecheckResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	var req PrecheckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
	}

	result, err := h.service.RunPrecheck(c.Request.Context(), uint(hostID), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, PrecheckResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, PrecheckResponse{Data: result})
}

func (h *Handler) ValidateRuntimeStorage(c *gin.Context) {
	var req RuntimeStorageValidationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, RuntimeStorageValidationResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	result, err := h.service.ValidateRuntimeStorage(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, RuntimeStorageValidationResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, RuntimeStorageValidationResponse{Data: result})
}

type InstallResponse struct {
	ErrorMsg string              `json:"error_msg"`
	Data     *InstallationStatus `json:"data"`
}

// @Tags installation
// @Accept json
// @Produce json
// @Param id path int true "主机ID"
// @Param request body InstallationRequest true "安装请求"
// @Success 200 {object} InstallResponse
// @Router /api/v1/hosts/{id}/install [post]
func (h *Handler) StartInstallation(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, InstallResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	var req InstallationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, InstallResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	req.HostID = strconv.FormatUint(hostID, 10)

	status, err := h.service.StartInstallation(c.Request.Context(), &req)
	if err != nil {
		if errors.Is(err, javaruntime.ErrInvalidJavaHome) || errors.Is(err, ErrRuntimeStorageNotReady) || errors.Is(err, ErrInstallationPathNotReady) || errors.Is(err, ErrInvalidPackagePath) {
			c.JSON(http.StatusBadRequest, InstallResponse{ErrorMsg: err.Error()})
			return
		}
		if errors.Is(err, ErrInstallationInProgress) {
			ctx := c.Request.Context()
			snapshot, snapErr := h.service.GetInstallationStatusSnapshot(ctx, uint(hostID))
			var msg string
			if snapErr == nil && snapshot != nil && snapshot.CurrentStep != "" {
				msg = fmt.Sprintf(
					locale.Pick(ctx,
						"主机 %d 已有进行中的安装任务（当前步骤: %s，进度: %d%%），请等待完成或取消后重试",
						"Host %d already has an installation in progress (step: %s, progress: %d%%); wait for it to finish or cancel and retry",
					),
					hostID, snapshot.CurrentStep, snapshot.Progress,
				)
			} else {
				msg = fmt.Sprintf(
					locale.Pick(ctx,
						"主机 %d 已有进行中的安装任务，请等待完成或取消后重试",
						"Host %d already has an installation in progress; wait for it to finish or cancel and retry",
					),
					hostID,
				)
			}
			c.JSON(http.StatusConflict, InstallResponse{ErrorMsg: msg})
			return
		}
		logger.Error(c.Request.Context(), "failed to start installation",
			zap.Uint64("host_id", hostID),
			zap.String("cluster_id", strings.TrimSpace(req.ClusterID)),
			zap.String("version", req.Version),
			zap.String("role", string(req.NodeRole)),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, InstallResponse{ErrorMsg: err.Error()})
		return
	}

	logger.Info(c.Request.Context(), "installation request accepted",
		zap.Uint64("host_id", hostID),
		zap.String("install_id", status.ID),
		zap.String("cluster_id", strings.TrimSpace(req.ClusterID)),
		zap.String("version", req.Version),
		zap.String("role", string(req.NodeRole)),
		zap.String("mode", string(req.InstallMode)),
	)
	c.JSON(http.StatusOK, InstallResponse{Data: status})
}

// @Tags installation
// @Produce json
// @Param id path int true "主机ID"
// @Success 200 {object} InstallResponse
// @Router /api/v1/hosts/{id}/install/status [get]
func (h *Handler) GetInstallationStatus(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, InstallResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	status, err := h.service.GetInstallationStatus(c.Request.Context(), uint(hostID))
	if err != nil {
		c.JSON(http.StatusNotFound, InstallResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, InstallResponse{Data: status})
}

type RetryStepRequest struct {
	Step string `json:"step" binding:"required"`
}

// @Tags installation
// @Accept json
// @Produce json
// @Param id path int true "主机ID"
// @Param request body RetryStepRequest true "重试请求"
// @Success 200 {object} InstallResponse
// @Router /api/v1/hosts/{id}/install/retry [post]
func (h *Handler) RetryStep(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, InstallResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	var req RetryStepRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, InstallResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	status, err := h.service.RetryStep(c.Request.Context(), uint(hostID), req.Step)
	if err != nil {
		if errors.Is(err, ErrInstallationNotFound) {
			c.JSON(http.StatusNotFound, InstallResponse{ErrorMsg: err.Error()})
			return
		}
		logger.Warn(c.Request.Context(), "failed to retry installation step",
			zap.Uint64("host_id", hostID),
			zap.String("step", req.Step),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, InstallResponse{ErrorMsg: err.Error()})
		return
	}

	logger.Info(c.Request.Context(), "installation step retry requested",
		zap.Uint64("host_id", hostID),
		zap.String("install_id", status.ID),
		zap.String("step", req.Step),
	)
	c.JSON(http.StatusOK, InstallResponse{Data: status})
}

// @Tags installation
// @Produce json
// @Param id path int true "主机ID"
// @Success 200 {object} InstallResponse
// @Router /api/v1/hosts/{id}/install/cancel [post]
func (h *Handler) CancelInstallation(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, InstallResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	status, err := h.service.CancelInstallation(c.Request.Context(), uint(hostID))
	if err != nil {
		if errors.Is(err, ErrInstallationNotFound) {
			c.JSON(http.StatusNotFound, InstallResponse{ErrorMsg: err.Error()})
			return
		}
		logger.Warn(c.Request.Context(), "failed to cancel installation",
			zap.Uint64("host_id", hostID),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, InstallResponse{ErrorMsg: err.Error()})
		return
	}

	logger.Info(c.Request.Context(), "installation cancelled",
		zap.Uint64("host_id", hostID),
		zap.String("install_id", status.ID),
		zap.String("cluster_id", status.ClusterID),
	)
	c.JSON(http.StatusOK, InstallResponse{Data: status})
}

type offlineBundleListResponse struct {
	ErrorMsg string              `json:"error_msg"`
	Data     []OfflineBundleInfo `json:"data"`
}

type offlineBundleResponse struct {
	ErrorMsg string             `json:"error_msg"`
	Data     *OfflineBundleInfo `json:"data"`
}

func (h *Handler) ListOfflineBundles(c *gin.Context) {
	items, err := h.service.ListOfflineBundles(c.Request.Context())
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.JSON(http.StatusOK, offlineBundleListResponse{Data: items})
}

func (h *Handler) CreateOfflineBundle(c *gin.Context) {
	var req OfflineBundleCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, offlineBundleResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	info, err := h.service.CreateOfflineBundle(c.Request.Context(), &req)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.JSON(http.StatusOK, offlineBundleResponse{Data: info})
}

func (h *Handler) DownloadOfflineBundle(c *gin.Context) {
	path, err := h.service.ResolveOfflineBundlePath(c.Param("name"))
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.FileAttachment(path, filepath.Base(path))
}

func (h *Handler) DeleteOfflineBundle(c *gin.Context) {
	if err := h.service.DeleteOfflineBundle(c.Request.Context(), c.Param("name")); err != nil {
		h.writePackageError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": true})
}

func (h *Handler) ImportOfflineBundleByName(c *gin.Context) {
	var req struct {
		FileName string `json:"file_name" form:"file_name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, offlineBundleResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	info, err := h.service.ImportOfflineBundleByName(c.Request.Context(), req.FileName)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.JSON(http.StatusOK, offlineBundleResponse{Data: info})
}

func (h *Handler) ImportOfflineBundle(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil || file == nil {
		c.JSON(http.StatusBadRequest, offlineBundleResponse{ErrorMsg: "file is required"})
		return
	}
	tmp, err := os.CreateTemp(config.GetTempDir(), "stx-offline-upload-*")
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	if err := c.SaveUploadedFile(file, tmpPath); err != nil {
		h.writePackageError(c, err)
		return
	}
	info, err := h.service.ImportOfflineBundle(c.Request.Context(), tmpPath)
	if err != nil {
		h.writePackageError(c, err)
		return
	}
	c.JSON(http.StatusOK, offlineBundleResponse{Data: info})
}

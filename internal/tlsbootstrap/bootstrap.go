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
package tlsbootstrap

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"go.uber.org/zap"
)

const (
	DefaultCertDirName = "certs"

	caCertName     = "ca.crt"
	caKeyName      = "ca.key"
	serverCertName = "server.crt"
	serverKeyName  = "server.key"

	defaultCAValidDays     = "36135"
	defaultServerValidDays = "36135"
)

type Result struct {
	TLSEnabled    bool
	CertFile      string
	KeyFile       string
	CAFile        string
	Generated     bool
	SkippedReason string
}

type Options struct {
	CertDir       string
	ExtraHosts    []string
	LookPath      func(file string) (string, error)
	CommandRunner func(name string, arg ...string) *exec.Cmd
}

func EnsureGRPCTLS(opts Options) (Result, error) {
	ctx := context.Background()
	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	runCmd := opts.CommandRunner
	if runCmd == nil {
		runCmd = exec.Command
	}

	certDir := opts.CertDir
	if certDir == "" {
		base := config.GetStorageConfig().BaseDir
		if base == "" {
			base = "./data/storage"
		}
		certDir = filepath.Join(base, DefaultCertDirName)
	}

	caCert := filepath.Join(certDir, caCertName)
	caKey := filepath.Join(certDir, caKeyName)
	serverCert := filepath.Join(certDir, serverCertName)
	serverKey := filepath.Join(certDir, serverKeyName)

	grpcCfg := config.GetGRPCConfig()

	if !grpcCfg.TLSEnabled {
		reason := "grpc.tls_enabled is false; gRPC TLS left disabled"
		logger.Info(ctx, "gRPC TLS disabled", zap.String("reason", reason))
		return Result{
			TLSEnabled:    false,
			CertFile:      grpcCfg.CertFile,
			KeyFile:       grpcCfg.KeyFile,
			CAFile:        caCert,
			SkippedReason: reason,
		}, nil
	}

	if grpcCfg.CertFile != "" && grpcCfg.KeyFile != "" &&
		fileExists(grpcCfg.CertFile) && fileExists(grpcCfg.KeyFile) {
		caForAgents := deriveCAPath(grpcCfg.CertFile, caCert)
		applyGRPCConfig(true, grpcCfg.CertFile, grpcCfg.KeyFile, grpcCfg.CAFile)
		logger.Info(ctx, "gRPC TLS enabled with configured certificates",
			zap.String("cert_file", grpcCfg.CertFile),
			zap.String("key_file", grpcCfg.KeyFile),
			zap.String("ca_file", caForAgents),
		)
		return Result{
			TLSEnabled:    true,
			CertFile:      grpcCfg.CertFile,
			KeyFile:       grpcCfg.KeyFile,
			CAFile:        caForAgents,
			Generated:     false,
			SkippedReason: "existing user certs",
		}, nil
	}

	if fileExists(caCert) && fileExists(serverCert) && fileExists(serverKey) {
		applyGRPCConfig(true, serverCert, serverKey, "")
		logger.Info(ctx, "gRPC TLS enabled with existing auto certificates", zap.String("cert_dir", certDir))
		return Result{
			TLSEnabled:    true,
			CertFile:      serverCert,
			KeyFile:       serverKey,
			CAFile:        caCert,
			Generated:     false,
			SkippedReason: "existing auto certs",
		}, nil
	}

	if anyCertMaterialExists(caCert, caKey, serverCert, serverKey) {
		config.Config.GRPC.TLSEnabled = false
		reason := "incomplete cert materials present; refusing overwrite"
		logger.Warn(ctx, "incomplete gRPC TLS certificate files detected, leaving TLS disabled",
			zap.String("cert_dir", certDir),
			zap.String("reason", reason),
		)
		return Result{
			TLSEnabled:    false,
			CertFile:      grpcCfg.CertFile,
			KeyFile:       grpcCfg.KeyFile,
			CAFile:        caCert,
			SkippedReason: reason,
		}, nil
	}

	opensslPath, err := lookPath("openssl")
	if err != nil || opensslPath == "" {
		config.Config.GRPC.TLSEnabled = false
		reason := "openssl not found; gRPC TLS left disabled"
		logger.Warn(ctx, "gRPC TLS requested but openssl was not found, leaving TLS disabled")
		return Result{
			TLSEnabled:    false,
			CertFile:      grpcCfg.CertFile,
			KeyFile:       grpcCfg.KeyFile,
			SkippedReason: reason,
		}, nil
	}

	if err := os.MkdirAll(certDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("create cert dir: %w", err)
	}

	hosts := collectSANHosts(opts.ExtraHosts)
	if err := generateCerts(runCmd, opensslPath, certDir, caCert, caKey, serverCert, serverKey, hosts); err != nil {
		return Result{}, err
	}

	applyGRPCConfig(true, serverCert, serverKey, "")
	logger.Info(ctx, "generated certificates with openssl and enabled gRPC TLS",
		zap.String("cert_dir", certDir),
		zap.Strings("san", hosts),
	)

	return Result{
		TLSEnabled: true,
		CertFile:   serverCert,
		KeyFile:    serverKey,
		CAFile:     caCert,
		Generated:  true,
	}, nil
}

func AgentCAPath() string {
	grpcCfg := config.GetGRPCConfig()
	if !grpcCfg.TLSEnabled || grpcCfg.CertFile == "" {
		return ""
	}
	base := config.GetStorageConfig().BaseDir
	if base == "" {
		base = "./data/storage"
	}
	defaultCA := filepath.Join(base, DefaultCertDirName, caCertName)
	return deriveCAPath(grpcCfg.CertFile, defaultCA)
}

func applyGRPCConfig(enabled bool, certFile, keyFile, caFile string) {
	config.Config.GRPC.TLSEnabled = enabled
	config.Config.GRPC.CertFile = certFile
	config.Config.GRPC.KeyFile = keyFile
	config.Config.GRPC.CAFile = caFile
}

func deriveCAPath(serverCert, fallback string) string {
	sibling := filepath.Join(filepath.Dir(serverCert), caCertName)
	if fileExists(sibling) {
		return sibling
	}
	if fileExists(fallback) {
		return fallback
	}
	return sibling
}

func collectSANHosts(extra []string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(h string) {
		h = strings.TrimSpace(h)
		if h == "" {
			return
		}
		h = strings.ToLower(h)
		if _, ok := seen[h]; ok {
			return
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}

	add("localhost")
	add("127.0.0.1")
	add("::1")

	if ext := config.GetExternalURL(); ext != "" {
		if u, err := url.Parse(ext); err == nil && u.Hostname() != "" {
			add(u.Hostname())
		} else {
			host := ext
			if strings.Contains(ext, "://") {
				host = strings.SplitN(ext, "://", 2)[1]
			}
			if i := strings.Index(host, "/"); i >= 0 {
				host = host[:i]
			}
			if h, _, err := net.SplitHostPort(host); err == nil {
				add(h)
			} else {
				add(host)
			}
		}
	}

	for _, h := range extra {
		add(h)
	}
	return out
}

func generateCerts(
	runCmd func(name string, arg ...string) *exec.Cmd,
	opensslPath string,
	certDir, caCert, caKey, serverCert, serverKey string,
	hosts []string,
) error {
	run := func(args ...string) error {
		cmd := runCmd(opensslPath, args...)
		cmd.Dir = certDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("openssl %v: %w (%s)", args, err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	if err := run("genrsa", "-out", caKeyName, "2048"); err != nil {
		return err
	}
	if err := run("req", "-x509", "-new", "-nodes",
		"-key", caKeyName,
		"-sha256", "-days", defaultCAValidDays,
		"-out", caCertName,
		"-subj", "/CN=STX-Local-CA"); err != nil {
		return err
	}

	if err := run("genrsa", "-out", serverKeyName, "2048"); err != nil {
		return err
	}
	if err := run("req", "-new",
		"-key", serverKeyName,
		"-out", "server.csr",
		"-subj", "/CN=stx-grpc"); err != nil {
		return err
	}

	extPath := filepath.Join(certDir, "server_ext.cnf")
	if err := os.WriteFile(extPath, []byte(buildExtConfig(hosts)), 0o644); err != nil {
		return fmt.Errorf("write openssl ext config: %w", err)
	}

	if err := run("x509", "-req",
		"-in", "server.csr",
		"-CA", caCertName,
		"-CAkey", caKeyName,
		"-CAcreateserial",
		"-out", serverCertName,
		"-days", defaultServerValidDays,
		"-sha256",
		"-extfile", "server_ext.cnf"); err != nil {
		return err
	}

	_ = os.Remove(filepath.Join(certDir, "server.csr"))
	_ = os.Remove(extPath)
	_ = os.Remove(filepath.Join(certDir, "ca.srl"))

	_ = os.Chmod(caKey, 0o600)
	_ = os.Chmod(serverKey, 0o600)
	_ = os.Chmod(caCert, 0o644)
	_ = os.Chmod(serverCert, 0o644)

	return nil
}

func buildExtConfig(hosts []string) string {
	var b strings.Builder
	b.WriteString("basicConstraints=CA:FALSE\n")
	b.WriteString("keyUsage=digitalSignature,keyEncipherment\n")
	b.WriteString("extendedKeyUsage=serverAuth\n")
	b.WriteString("subjectAltName=@alt_names\n\n")
	b.WriteString("[alt_names]\n")
	dnsIdx, ipIdx := 1, 1
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			fmt.Fprintf(&b, "IP.%d = %s\n", ipIdx, h)
			ipIdx++
			continue
		}
		fmt.Fprintf(&b, "DNS.%d = %s\n", dnsIdx, h)
		dnsIdx++
	}
	return b.String()
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func anyCertMaterialExists(paths ...string) bool {
	for _, p := range paths {
		if fileExists(p) {
			return true
		}
	}
	return false
}

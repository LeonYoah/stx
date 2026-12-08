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

package grpc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/LeonYoah/stx/internal/apps/agent"
	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/host"
	appLogger "github.com/LeonYoah/stx/internal/logger"
	pb "github.com/LeonYoah/stx/internal/proto/agent"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

const (
	DefaultGRPCPort = 17890

	DefaultMaxRecvMsgSize = 16 * 1024 * 1024

	DefaultMaxSendMsgSize = 16 * 1024 * 1024

	DefaultHeartbeatInterval = 10
)

var (
	ErrServerNotRunning = errors.New("grpc: server is not running")

	ErrServerAlreadyRunning = errors.New("grpc: server is already running")

	ErrInvalidTLSConfig = errors.New("grpc: invalid TLS configuration")
)

type ServerConfig struct {
	Port int

	TLSEnabled bool

	CertFile string

	KeyFile string

	CAFile string

	MaxRecvMsgSize int

	MaxSendMsgSize int

	HeartbeatInterval int
}

type Server struct {
	pb.UnimplementedAgentServiceServer

	config *ServerConfig

	grpcServer *grpc.Server

	agentManager *agent.Manager

	hostService *host.Service

	auditRepo *audit.Repository

	logger *zap.Logger

	running bool

	listener net.Listener

	metricsUnary  grpc.UnaryServerInterceptor
	metricsStream grpc.StreamServerInterceptor
}

func NewServer(config *ServerConfig, agentManager *agent.Manager, hostService *host.Service, auditRepo *audit.Repository, logger *zap.Logger) *Server {
	if config == nil {
		config = &ServerConfig{}
	}

	if config.Port <= 0 {
		config.Port = DefaultGRPCPort
	}
	if config.MaxRecvMsgSize <= 0 {
		config.MaxRecvMsgSize = DefaultMaxRecvMsgSize
	}
	if config.MaxSendMsgSize <= 0 {
		config.MaxSendMsgSize = DefaultMaxSendMsgSize
	}
	if config.HeartbeatInterval <= 0 {
		config.HeartbeatInterval = DefaultHeartbeatInterval
	}

	if logger == nil {
		logger = appLogger.Named("grpc")
	}

	return &Server{
		config:       config,
		agentManager: agentManager,
		hostService:  hostService,
		auditRepo:    auditRepo,
		logger:       logger,
	}
}

func (s *Server) Start(ctx context.Context) error {
	if s.running {
		return ErrServerAlreadyRunning
	}

	opts, err := s.buildServerOptions()
	if err != nil {
		return fmt.Errorf("failed to build server options: %w", err)
	}

	s.grpcServer = grpc.NewServer(opts...)

	pb.RegisterAgentServiceServer(s.grpcServer, s)

	addr := fmt.Sprintf(":%d", s.config.Port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	s.listener = listener

	s.running = true
	s.logger.Info("gRPC server starting",
		zap.Int("port", s.config.Port),
		zap.Bool("tls_enabled", s.config.TLSEnabled),
	)

	go func() {
		if err := s.grpcServer.Serve(listener); err != nil {
			s.logger.Error("gRPC server error", zap.Error(err))
		}
	}()

	return nil
}

func (s *Server) Stop() {
	if !s.running {
		return
	}

	s.logger.Info("Stopping gRPC server")

	if s.grpcServer != nil {
		done := make(chan struct{})
		go func() {
			s.grpcServer.GracefulStop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			s.logger.Warn("gRPC graceful stop timed out, forcing immediate stop")
			s.grpcServer.Stop()
			<-done
		}
	}

	s.running = false
	s.logger.Info("gRPC server stopped")
}

func (s *Server) IsRunning() bool {
	return s.running
}

func (s *Server) GetPort() int {
	return s.config.Port
}

func (s *Server) SetMetricsInterceptors(unary grpc.UnaryServerInterceptor, stream grpc.StreamServerInterceptor) {
	s.metricsUnary = unary
	s.metricsStream = stream
}

func (s *Server) buildServerOptions() ([]grpc.ServerOption, error) {
	var opts []grpc.ServerOption

	opts = append(opts,
		grpc.MaxRecvMsgSize(s.config.MaxRecvMsgSize),
		grpc.MaxSendMsgSize(s.config.MaxSendMsgSize),
	)

	opts = append(opts,
		grpc.KeepaliveParams(keepalive.ServerParameters{
			Time:    2 * time.Minute,
			Timeout: 20 * time.Second,
		}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             5 * time.Second,
			PermitWithoutStream: true,
		}),
	)

	if s.config.TLSEnabled {
		creds, err := s.loadTLSCredentials()
		if err != nil {
			return nil, err
		}
		opts = append(opts, grpc.Creds(creds))
	}

	unaryInterceptors := []grpc.UnaryServerInterceptor{
		s.loggingUnaryInterceptor,
		s.recoveryUnaryInterceptor,
	}
	streamInterceptors := []grpc.StreamServerInterceptor{
		s.loggingStreamInterceptor,
		s.recoveryStreamInterceptor,
	}
	if s.metricsUnary != nil {
		unaryInterceptors = append(unaryInterceptors, s.metricsUnary)
	}
	if s.metricsStream != nil {
		streamInterceptors = append(streamInterceptors, s.metricsStream)
	}
	opts = append(opts,
		grpc.ChainUnaryInterceptor(unaryInterceptors...),
		grpc.ChainStreamInterceptor(streamInterceptors...),
	)

	return opts, nil
}

func (s *Server) loadTLSCredentials() (credentials.TransportCredentials, error) {
	cert, err := tls.LoadX509KeyPair(s.config.CertFile, s.config.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load server certificate: %w", err)
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}

	if s.config.CAFile != "" {
		caCert, err := os.ReadFile(s.config.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA certificate: %w", err)
		}

		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, ErrInvalidTLSConfig
		}

		tlsConfig.ClientCAs = caCertPool
		tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return credentials.NewTLS(tlsConfig), nil
}

func (s *Server) loggingUnaryInterceptor(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
	start := time.Now()

	peerAddr := "unknown"
	if p, ok := peer.FromContext(ctx); ok {
		peerAddr = p.Addr.String()
	}

	resp, err := handler(ctx, req)

	duration := time.Since(start)
	if err != nil {
		s.logger.Warn("gRPC unary call failed",
			zap.String("method", info.FullMethod),
			zap.String("peer", peerAddr),
			zap.Duration("duration", duration),
			zap.Error(err),
		)
	} else {
		s.logger.Debug("gRPC unary call completed",
			zap.String("method", info.FullMethod),
			zap.String("peer", peerAddr),
			zap.Duration("duration", duration),
		)
	}

	return resp, err
}

func (s *Server) recoveryUnaryInterceptor(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp interface{}, err error) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("gRPC unary handler panic",
				zap.String("method", info.FullMethod),
				zap.Any("panic", r),
			)
			err = status.Errorf(codes.Internal, "internal server error")
		}
	}()

	return handler(ctx, req)
}

func (s *Server) loggingStreamInterceptor(srv interface{}, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	start := time.Now()

	peerAddr := "unknown"
	if p, ok := peer.FromContext(ss.Context()); ok {
		peerAddr = p.Addr.String()
	}

	s.logger.Debug("gRPC stream started",
		zap.String("method", info.FullMethod),
		zap.String("peer", peerAddr),
	)

	err := handler(srv, ss)

	duration := time.Since(start)
	if err != nil {
		code := status.Code(err)
		if code == codes.InvalidArgument || code == codes.NotFound {
			s.logger.Debug("gRPC stream ended with expected error",
				zap.String("method", info.FullMethod),
				zap.String("peer", peerAddr),
				zap.Duration("duration", duration),
				zap.Error(err),
			)
		} else {
			s.logger.Warn("gRPC stream ended with error",
				zap.String("method", info.FullMethod),
				zap.String("peer", peerAddr),
				zap.Duration("duration", duration),
				zap.Error(err),
			)
		}
	} else {
		s.logger.Debug("gRPC stream ended",
			zap.String("method", info.FullMethod),
			zap.String("peer", peerAddr),
			zap.Duration("duration", duration),
		)
	}

	return err
}

func (s *Server) recoveryStreamInterceptor(srv interface{}, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("gRPC stream handler panic",
				zap.String("method", info.FullMethod),
				zap.Any("panic", r),
			)
			err = status.Errorf(codes.Internal, "internal server error")
		}
	}()

	return handler(srv, ss)
}

/*
 * MIT License
 *
 * Copyright (c) 2025 linux.do
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

package cmd

import (
	"context"
	"fmt"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db/migrator"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/layoutheal"
	"github.com/LeonYoah/stx/internal/router"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

func newServerCommand(serverRunner func() error) *cobra.Command {
	return &cobra.Command{
		Use:   "server",
		Short: "Start the STX API server",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(_ *cobra.Command, _ []string) error {
			return serverRunner()
		},
	}
}

func newAPICompatibilityCommand(serverRunner func() error) *cobra.Command {
	return &cobra.Command{
		Use:        "api",
		Short:      "Start the STX API server",
		Args:       usageArgs(cobra.NoArgs),
		Hidden:     true,
		Deprecated: "use \"stx server\" instead",
		RunE: func(_ *cobra.Command, _ []string) error {
			return serverRunner()
		},
	}
}

func runServer() error {
	if err := config.ServerConfigError(); err != nil {
		return fmt.Errorf("load server configuration: %w", err)
	}
	if err := logger.Init(); err != nil {
		return fmt.Errorf("initialize logger: %w", err)
	}
	defer func() { _ = logger.Sync() }()

	migrator.Migrate()

	ctx := context.Background()
	healResult, healErr := layoutheal.Heal(ctx, layoutheal.Options{})
	if healErr != nil {
		logger.Warn(ctx, "install layout heal failed", zap.Error(healErr))
	}
	if healResult.InstallDir != "" {
		go layoutheal.ReapLegacyObservability(context.Background(), healResult.InstallDir,
			layoutheal.DefaultReapWindow, layoutheal.DefaultReapInterval)
	}

	router.Serve()
	return nil
}

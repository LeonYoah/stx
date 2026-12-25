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

package cmd

import (
	"net/http"
	"net/url"
	"os"
	"strings"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func addHostWriteCommands(root *cobra.Command, storeProvider authStoreProvider) {
	hostCommand := childCommand(root, "host")
	if hostCommand == nil {
		panic("generated host command is missing")
	}
	hostCommand.AddCommand(
		newHostCreateCommand(storeProvider),
		newHostRegisterClustersCommand(storeProvider),
		newHostUpdateCommand(storeProvider),
		newHostTestK8sCommand(storeProvider),
		newHostInspectKubeconfigCommand(storeProvider),
	)
}

func newHostRegisterClustersCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var environment string
	var dirs []string
	command := &cobra.Command{Use: "register-clusters <host-id>", Short: "Register discovered clusters by installation directory", Example: "stx host register-clusters 10 --install-dir /opt/seatunnel --environment test --confirm", Args: usageArgs(cobra.ExactArgs(1)), RunE: func(command *cobra.Command, args []string) error {
		body := map[string]any{"install_dirs": dirs, "environment": environment}
		return executeHostWrite(command, storeProvider, "host.register-clusters", &options, http.MethodPost, "/api/v1/hosts/"+url.PathEscape(args[0])+"/discover/confirm", body, "stx cluster list")
	}}
	addSecureWriteFlags(command, &options)
	command.Flags().StringArrayVar(&dirs, "install-dir", nil, "Discovered cluster installation directory (repeatable)")
	_ = command.MarkFlagRequired("install-dir")
	command.Flags().StringVar(&environment, "environment", "", "Cluster environment (dev, test, prod or empty)")
	return command
}

func newHostCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, hostType, description, ipAddress, dockerAPIURL, dockerCertPath, k8sAPIURL, k8sNamespace, requestFile string
	var sshPort int
	var dockerTLSEnabled bool
	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a host",
		Example: "stx host create --name node-2 --ip-address 192.0.2.20 --environment dev --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if strings.TrimSpace(name) == "" {
					return clioutput.NewError(clioutput.CodeUsage, "--name is required", clioutput.ExitUsage, false)
				}
				body = map[string]any{"name": strings.TrimSpace(name)}
				setChangedString(command, body, "host-type", hostType)
				setChangedString(command, body, "description", description)
				setChangedString(command, body, "ip-address", ipAddress)
				setChangedInt(command, body, "ssh-port", sshPort)
				setChangedString(command, body, "docker-api-url", dockerAPIURL)
				setChangedBool(command, body, "docker-tls-enabled", dockerTLSEnabled)
				setChangedString(command, body, "docker-cert-path", dockerCertPath)
				setChangedString(command, body, "k8s-api-url", k8sAPIURL)
				setChangedString(command, body, "k8s-namespace", k8sNamespace)
				setK8sCredentialFlags(command, body)
			}
			setChangedString(command, body, "environment", mustGetStringFlag(command, "environment"))
			return executeHostWrite(command, storeProvider, "host.create", &options, http.MethodPost, "/api/v1/hosts", body, "stx host list")
		},
	}
	addSecureWriteFlags(command, &options)
	addHostFields(command, &name, &description, &ipAddress, &sshPort, &dockerAPIURL, &dockerTLSEnabled, &dockerCertPath, &k8sAPIURL, &k8sNamespace)
	addK8sCredentialFlags(command)
	command.Flags().StringVar(&hostType, "host-type", "", "Host type: bare_metal, docker, or kubernetes")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body, including Kubernetes credentials when needed")
	return command
}

func newHostUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, description, ipAddress, dockerAPIURL, dockerCertPath, k8sAPIURL, k8sNamespace, requestFile string
	var sshPort int
	var dockerTLSEnabled bool
	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update a host",
		Example: "stx host update 10 --description test-node --environment test --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
				setChangedString(command, body, "name", name)
				setChangedString(command, body, "description", description)
				setChangedString(command, body, "ip-address", ipAddress)
				setChangedInt(command, body, "ssh-port", sshPort)
				setChangedString(command, body, "docker-api-url", dockerAPIURL)
				setChangedBool(command, body, "docker-tls-enabled", dockerTLSEnabled)
				setChangedString(command, body, "docker-cert-path", dockerCertPath)
				setChangedString(command, body, "k8s-api-url", k8sAPIURL)
				setChangedString(command, body, "k8s-namespace", k8sNamespace)
				setK8sCredentialFlags(command, body)
			}
			setChangedString(command, body, "environment", mustGetStringFlag(command, "environment"))
			if len(body) == 0 {
				return clioutput.NewError(clioutput.CodeUsage, "at least one update flag or --request-file is required", clioutput.ExitUsage, false)
			}
			path := "/api/v1/hosts/" + url.PathEscape(args[0])
			return executeHostWrite(command, storeProvider, "host.update", &options, http.MethodPut, path, body, "stx host get "+args[0])
		},
	}
	addSecureWriteFlags(command, &options)
	addHostFields(command, &name, &description, &ipAddress, &sshPort, &dockerAPIURL, &dockerTLSEnabled, &dockerCertPath, &k8sAPIURL, &k8sNamespace)
	addK8sCredentialFlags(command)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body, including Kubernetes credentials when needed")
	return command
}

func setK8sCredentialFlags(command *cobra.Command, body map[string]any) {
	setChangedString(command, body, "k8s-auth-mode", mustGetStringFlag(command, "k8s-auth-mode"))
	setChangedString(command, body, "k8s-access-mode", mustGetStringFlag(command, "k8s-access-mode"))
	setChangedString(command, body, "k8s-context", mustGetStringFlag(command, "k8s-context"))
	setChangedString(command, body, "k8s-default-service-account", mustGetStringFlag(command, "k8s-default-service-account"))
	setChangedString(command, body, "k8s-ca-cert", resolveFileReferenceFlag(command, "k8s-ca-cert"))
	setChangedString(command, body, "k8s-kubeconfig", resolveFileReferenceFlag(command, "k8s-kubeconfig"))
	setChangedString(command, body, "k8s-token", resolveFileReferenceFlag(command, "k8s-token"))
	if command.Flags().Changed("k8s-insecure-skip-tls") {
		v, _ := command.Flags().GetBool("k8s-insecure-skip-tls")
		body["k8s_insecure_skip_tls"] = v
	}
}

func mustGetStringFlag(command *cobra.Command, name string) string {
	v, _ := command.Flags().GetString(name)
	return v
}

func resolveFileReference(value string) string {
	if !strings.HasPrefix(value, "@") || len(value) <= 1 {
		return value
	}
	data, err := os.ReadFile(strings.TrimPrefix(value, "@"))
	if err != nil {
		return value
	}
	return string(data)
}

func resolveFileReferenceFlag(command *cobra.Command, name string) string {
	if !command.Flags().Changed(name) {
		return ""
	}
	v, _ := command.Flags().GetString(name)
	return resolveFileReference(v)
}

func addK8sCredentialFlags(command *cobra.Command) {
	command.Flags().String("k8s-auth-mode", "", "Kubernetes auth mode: kubeconfig, token, or in_cluster (Pod only)")
	command.Flags().String("k8s-access-mode", "", "Kubernetes access mode: in_cluster or external")
	command.Flags().String("k8s-context", "", "Kubeconfig context name to activate")
	command.Flags().String("k8s-default-service-account", "", "Default Kubernetes ServiceAccount for SeaTunnel engine pods (minimal RBAC mode)")
	command.Flags().String("k8s-kubeconfig", "", "Kubeconfig content or @path/to/kubeconfig")
	command.Flags().String("k8s-token", "", "Bearer token or @path/to/token")
	command.Flags().String("k8s-ca-cert", "", "CA certificate PEM or @path/to/ca.crt (token mode)")
	command.Flags().Bool("k8s-insecure-skip-tls", false, "Skip API server TLS verification (token mode, test only)")
}

func newHostTestK8sCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, k8sAPIURL, k8sNamespace, requestFile string
	var hostID uint
	command := &cobra.Command{
		Use:     "test-k8s",
		Short:   "Probe draft or rotation Kubernetes credentials before saving",
		Example: "stx host test-k8s --k8s-auth-mode kubeconfig --k8s-kubeconfig @~/.kube/config --k8s-namespace seatunnel",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
				if hostID > 0 {
					body["host_id"] = hostID
				}
				setChangedString(command, body, "k8s-api-url", k8sAPIURL)
				setChangedString(command, body, "k8s-namespace", k8sNamespace)
				setK8sCredentialFlags(command, body)
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/hosts/k8s/test-connection", body, nil, &data)
			if err != nil {
				return err
			}
			return renderWriteResult(command, "host.k8s-test-draft", requestID, data, "")
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local CLI namespace to use")
	command.Flags().UintVar(&hostID, "host-id", 0, "Existing host ID when validating credential rotation")
	command.Flags().StringVar(&k8sAPIURL, "k8s-api-url", "", "Kubernetes API URL (or server override for kubeconfig)")
	command.Flags().StringVar(&k8sNamespace, "k8s-namespace", "", "Kubernetes namespace")
	addK8sCredentialFlags(command)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func newHostInspectKubeconfigCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, kubeconfig, k8sContext, requestFile string
	command := &cobra.Command{
		Use:     "inspect-kubeconfig",
		Short:   "Inspect kubeconfig contexts and warnings",
		Example: "stx host inspect-kubeconfig --kubeconfig @~/.kube/config",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = map[string]any{
					"kubeconfig": resolveFileReference(kubeconfig),
				}
				if strings.TrimSpace(k8sContext) != "" {
					body["context"] = strings.TrimSpace(k8sContext)
				}
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/hosts/k8s/inspect-kubeconfig", body, nil, &data)
			if err != nil {
				return err
			}
			return renderWriteResult(command, "host.k8s-inspect-kubeconfig", requestID, data, "")
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local CLI namespace to use")
	command.Flags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig content or @path/to/kubeconfig")
	command.Flags().StringVar(&k8sContext, "context", "", "Preferred kubeconfig context name")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func addHostFields(command *cobra.Command, name, description, ipAddress *string, sshPort *int, dockerAPIURL *string, dockerTLSEnabled *bool, dockerCertPath, k8sAPIURL, k8sNamespace *string) {
	command.Flags().StringVar(name, "name", "", "Host name")
	command.Flags().String("environment", "", "Host environment: dev, test, prod or empty to clear")
	command.Flags().StringVar(description, "description", "", "Host description")
	command.Flags().StringVar(ipAddress, "ip-address", "", "Bare-metal host IP address")
	command.Flags().IntVar(sshPort, "ssh-port", 0, "Bare-metal SSH port")
	command.Flags().StringVar(dockerAPIURL, "docker-api-url", "", "Docker API URL")
	command.Flags().BoolVar(dockerTLSEnabled, "docker-tls-enabled", false, "Enable Docker TLS")
	command.Flags().StringVar(dockerCertPath, "docker-cert-path", "", "Docker certificate path")
	command.Flags().StringVar(k8sAPIURL, "k8s-api-url", "", "Kubernetes API URL")
	command.Flags().StringVar(k8sNamespace, "k8s-namespace", "", "Kubernetes namespace")
}

func executeHostWrite(command *cobra.Command, storeProvider authStoreProvider, operationID string, options *secureWriteOptions, method, path string, body map[string]any, nextCommand string) error {
	client, headers, err := prepareSecureWrite(command, storeProvider, operationID, options, hostOperationImpact(operationID))
	if err != nil {
		return err
	}
	var data any
	requestID, err := client.RequestWithHeaders(command.Context(), method, path, body, headers, &data)
	if err != nil {
		return handleSecureWriteError(command, operationID, err)
	}
	return renderWriteResult(command, operationID, requestID, data, nextCommand)
}

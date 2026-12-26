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

package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/LeonYoah/stx/internal/operation"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const lifecycleCLITimeout = 10 * time.Minute

var routeParameterPattern = regexp.MustCompile(`:([A-Za-z][A-Za-z0-9_-]*)`)

var reservedFlags = map[string]struct{}{
	"namespace":       {},
	"request-file":    {},
	"confirm":         {},
	"idempotency-key": {},
	"confirmation-id": {},
	"output":          {},
	"format":          {},
	"pick":            {},
	"help":            {},
}

type Client interface {
	Capabilities(ctx context.Context) (string, cliClient.CapabilityData, error)
	Request(ctx context.Context, method, path string, requestBody any, result any) (string, error)
	RequestWithHeaders(ctx context.Context, method, path string, requestBody any, headers map[string]string, result any) (string, error)
}

type ClientFactory func(namespace string) (Client, error)

type queryFlagValue struct {
	single   *string
	repeated *[]string
	boolVal  *bool
}

type bodyFlagValue struct {
	spec    operation.InputSpec
	strVal  *string
	intVal  *int
	boolVal *bool
}

type writeOptions struct {
	confirmed      bool
	idempotencyKey string
	confirmationID string
}

func Build(specs []operation.OperationSpec, clientFactory ClientFactory) ([]*cobra.Command, error) {
	if clientFactory == nil {
		return nil, fmt.Errorf("client factory is required")
	}

	nodes := make(map[string]*cobra.Command)
	leaves := make(map[string]string)
	rootNames := make([]string, 0)
	for _, item := range specs {
		spec := item
		if err := validateSpec(spec); err != nil {
			return nil, fmt.Errorf("operation %s: %w", spec.ID, err)
		}

		var parent *cobra.Command
		for index, part := range spec.CommandPath {
			path := strings.Join(spec.CommandPath[:index+1], " ")
			current, exists := nodes[path]
			if !exists {
				current = newGroupCommand(part, path)
				nodes[path] = current
				if parent == nil {
					rootNames = append(rootNames, path)
				} else {
					parent.AddCommand(current)
				}
			}
			parent = current
		}

		leafPath := strings.Join(spec.CommandPath, " ")
		if existingID, exists := leaves[leafPath]; exists {
			return nil, fmt.Errorf("command path %q is shared by %q and %q", leafPath, existingID, spec.ID)
		}
		leaves[leafPath] = spec.ID
		configureLeaf(parent, spec, clientFactory)
	}

	sort.Strings(rootNames)
	result := make([]*cobra.Command, 0, len(rootNames))
	for _, name := range rootNames {
		result = append(result, nodes[name])
	}
	return result, nil
}

func newGroupCommand(name, path string) *cobra.Command {
	command := &cobra.Command{
		Use:          name,
		Short:        "STX " + path + " commands",
		SilenceUsage: true,
		Args:         noArgs,
	}
	command.RunE = func(command *cobra.Command, _ []string) error {
		return command.Help()
	}
	return command
}

func configureLeaf(command *cobra.Command, spec operation.OperationSpec, clientFactory ClientFactory) {
	discovery := spec.ID == "host.discovery.process.list" || spec.ID == "host.k8s-discover"
	var fullJSON bool
	if discovery {
		command.Flags().BoolVar(&fullJSON, "json", false, "Show the complete discovery JSON including per-file checks")
	}
	pathInputs := inputsAt(spec, operation.InputPath)
	queryInputs := inputsAt(spec, operation.InputQuery)
	bodyInputs := inputsAt(spec, operation.InputBody)
	namedBodyInputs := namedBodySpecs(bodyInputs)
	queryValues := make(map[string]queryFlagValue, len(queryInputs))
	bodyValues := make(map[string]bodyFlagValue, len(namedBodyInputs))
	var namespace string
	var requestFile string
	var write writeOptions

	useParts := []string{command.Name()}
	for _, input := range pathInputs {
		useParts = append(useParts, "<"+input.Name+">")
	}
	command.Use = strings.Join(useParts, " ")
	command.Short = spec.Summary
	command.Long = longDescription(spec)
	command.Example = spec.Example
	command.Args = exactArgs(len(pathInputs))
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	if len(bodyInputs) > 0 {
		command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	}
	if spec.Risk != operation.RiskR0 {
		command.Flags().BoolVar(&write.confirmed, "confirm", false, "Confirm the operation impact")
		command.Flags().StringVar(&write.idempotencyKey, "idempotency-key", "", "Stable key for retrying the same request")
		command.Flags().StringVar(&write.confirmationID, "confirmation-id", "", "One-time confirmation ID returned by STX")
	}
	for _, input := range queryInputs {
		flagName := operation.EffectiveFlagName(input)
		if input.Repeated {
			value := new([]string)
			queryValues[input.Name] = queryFlagValue{repeated: value}
			registerStringArrayFlag(command, value, flagName, input.Aliases, input.Description)
			continue
		}
		if strings.TrimSpace(input.Type) == "bool" {
			value := new(bool)
			queryValues[input.Name] = queryFlagValue{boolVal: value}
			registerBoolFlag(command, value, flagName, input.Aliases, input.Description)
			continue
		}
		value := new(string)
		queryValues[input.Name] = queryFlagValue{single: value}
		registerStringFlag(command, value, flagName, input.Aliases, input.Description)
	}
	for _, input := range namedBodyInputs {
		flagName := operation.EffectiveFlagName(input)
		bv := bodyFlagValue{spec: input}
		switch strings.TrimSpace(input.Type) {
		case "int":
			bv.intVal = new(int)
			registerIntFlag(command, bv.intVal, flagName, input.Aliases, input.Description)
		case "bool":
			bv.boolVal = new(bool)
			registerBoolFlag(command, bv.boolVal, flagName, input.Aliases, input.Description)
		default:
			bv.strVal = new(string)
			registerStringFlag(command, bv.strVal, flagName, input.Aliases, input.Description)
		}
		bodyValues[input.Name] = bv
	}
	command.RunE = func(command *cobra.Command, args []string) error {
		requestPath, err := buildRequestPath(command, spec, pathInputs, queryInputs, queryValues, args)
		if err != nil {
			return err
		}
		if spec.Risk != operation.RiskR0 && !write.confirmed {
			return clioutput.NewError(clioutput.CodeConflict, "write operation requires --confirm", clioutput.ExitConflict, false)
		}
		requestBody, err := buildRequestBody(command, bodyInputs, bodyValues, requestFile)
		if err != nil {
			return err
		}
		client, err := clientFactory(namespace)
		if err != nil {
			return err
		}
		client = withLifecycleTimeout(client, spec)
		if err := checkCapability(command.Context(), client, spec); err != nil {
			return err
		}

		headers, err := prepareWriteHeaders(command, spec, &write)
		if err != nil {
			return err
		}

		var data any
		var requestID string
		if len(headers) == 0 {
			requestID, err = client.Request(command.Context(), strings.ToUpper(spec.Method), requestPath, requestBody, &data)
		} else {
			requestID, err = client.RequestWithHeaders(command.Context(), strings.ToUpper(spec.Method), requestPath, requestBody, headers, &data)
		}
		if err != nil {
			return handleConfirmationError(command, spec.ID, err, write.idempotencyKey)
		}
		options, err := clioutput.OptionsFromCommand(command)
		if err != nil {
			return err
		}
		if discovery {
			if fullJSON {
				options.Format = clioutput.FormatJSON
			} else {
				summarizeDiscovery(data)
			}
		}
		result := clioutput.NewResult(spec.ID, requestID, data)
		renderer := clioutput.NewRenderer(command.OutOrStdout(), clioutput.NewEventWriter(command.ErrOrStderr()))
		if renderErr := renderer.Render(result, options); renderErr != nil {
			return renderErr
		}
		return lifecycleBusinessFailure(spec, data, requestID)
	}
}

func registerStringFlag(command *cobra.Command, target *string, name string, aliases []string, description string) {
	command.Flags().StringVar(target, name, "", description)
	for _, alias := range aliases {
		trimmed := strings.TrimSpace(alias)
		if trimmed == "" {
			continue
		}
		command.Flags().StringVar(target, trimmed, "", description)
		_ = command.Flags().MarkHidden(trimmed)
	}
}

func registerStringArrayFlag(command *cobra.Command, target *[]string, name string, aliases []string, description string) {
	command.Flags().StringArrayVar(target, name, nil, description)
	for _, alias := range aliases {
		trimmed := strings.TrimSpace(alias)
		if trimmed == "" {
			continue
		}
		command.Flags().StringArrayVar(target, trimmed, nil, description)
		_ = command.Flags().MarkHidden(trimmed)
	}
}

func registerIntFlag(command *cobra.Command, target *int, name string, aliases []string, description string) {
	command.Flags().IntVar(target, name, 0, description)
	for _, alias := range aliases {
		trimmed := strings.TrimSpace(alias)
		if trimmed == "" {
			continue
		}
		command.Flags().IntVar(target, trimmed, 0, description)
		_ = command.Flags().MarkHidden(trimmed)
	}
}

func registerBoolFlag(command *cobra.Command, target *bool, name string, aliases []string, description string) {
	command.Flags().BoolVar(target, name, false, description)
	for _, alias := range aliases {
		trimmed := strings.TrimSpace(alias)
		if trimmed == "" {
			continue
		}
		command.Flags().BoolVar(target, trimmed, false, description)
		_ = command.Flags().MarkHidden(trimmed)
	}
}

func isOpaqueBodyInput(input operation.InputSpec) bool {
	return input.Location == operation.InputBody && strings.TrimSpace(input.Name) == "request"
}

func namedBodySpecs(bodyInputs []operation.InputSpec) []operation.InputSpec {
	named := make([]operation.InputSpec, 0, len(bodyInputs))
	for _, input := range bodyInputs {
		if !isOpaqueBodyInput(input) {
			named = append(named, input)
		}
	}
	return named
}

func inputFlagChanged(command *cobra.Command, input operation.InputSpec) bool {
	if command.Flags().Changed(operation.EffectiveFlagName(input)) {
		return true
	}
	for _, alias := range input.Aliases {
		if command.Flags().Changed(strings.TrimSpace(alias)) {
			return true
		}
	}
	return false
}

func validateSpec(spec operation.OperationSpec) error {
	if len(spec.CommandPath) == 0 {
		return fmt.Errorf("command path is empty")
	}
	if strings.TrimSpace(spec.Summary) == "" {
		return fmt.Errorf("command summary is empty")
	}
	if spec.Mode != operation.ModeNormal {
		return fmt.Errorf("generated command only supports normal operations")
	}
	switch strings.ToUpper(strings.TrimSpace(spec.Method)) {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return fmt.Errorf("generated command only supports GET, POST, PUT, PATCH, or DELETE operations")
	}
	bodyInputs := inputsAt(spec, operation.InputBody)
	if len(bodyInputs) > 0 && !methodSupportsJSONBody(spec.Method) {
		return fmt.Errorf("%s operations cannot use a generated JSON request body", strings.ToUpper(strings.TrimSpace(spec.Method)))
	}
	placeholders := routeParameterPattern.FindAllStringSubmatch(spec.Route, -1)
	pathInputs := inputsAt(spec, operation.InputPath)
	if len(placeholders) != len(pathInputs) {
		return fmt.Errorf("route placeholders do not match path inputs")
	}
	for index, placeholder := range placeholders {
		if placeholder[1] != pathInputs[index].Name || !pathInputs[index].Required {
			return fmt.Errorf("route placeholder %q must have a matching required path input", placeholder[1])
		}
	}
	seenFlags := make(map[string]struct{}, len(spec.Input))
	hasOpaqueBody := false
	hasNamedBody := false
	for _, input := range spec.Input {
		if input.Location == operation.InputHeader && isGeneratedSafetyHeader(input.Name) {
			continue
		}
		if input.Location != operation.InputPath && input.Location != operation.InputQuery && input.Location != operation.InputBody {
			return fmt.Errorf("input %q uses unsupported location %q", input.Name, input.Location)
		}
		if input.Repeated && input.Location != operation.InputQuery {
			return fmt.Errorf("input %q can only be repeated at query location", input.Name)
		}
		switch strings.TrimSpace(input.Type) {
		case "", "string", "int", "bool":
		default:
			return fmt.Errorf("input %q has unsupported type %q", input.Name, input.Type)
		}
		if input.Location == operation.InputBody {
			if isOpaqueBodyInput(input) {
				hasOpaqueBody = true
			} else {
				hasNamedBody = true
			}
		}
		if input.Location == operation.InputQuery || (input.Location == operation.InputBody && !isOpaqueBodyInput(input)) {
			primary := operation.EffectiveFlagName(input)
			if _, reserved := reservedFlags[primary]; reserved {
				return fmt.Errorf("input %q flag %q collides with reserved CLI flag", input.Name, primary)
			}
			if _, dup := seenFlags[primary]; dup {
				return fmt.Errorf("duplicate CLI flag %q", primary)
			}
			seenFlags[primary] = struct{}{}
			for _, alias := range input.Aliases {
				trimmed := strings.TrimSpace(alias)
				if trimmed == "" {
					return fmt.Errorf("input %q has empty CLI alias", input.Name)
				}
				if _, reserved := reservedFlags[trimmed]; reserved {
					return fmt.Errorf("input %q alias %q collides with reserved CLI flag", input.Name, trimmed)
				}
				if _, dup := seenFlags[trimmed]; dup {
					return fmt.Errorf("duplicate CLI flag alias %q", trimmed)
				}
				seenFlags[trimmed] = struct{}{}
			}
		}
	}
	if hasOpaqueBody && hasNamedBody {
		return fmt.Errorf("cannot combine opaque request body with named body fields")
	}
	return nil
}

func buildRequestBody(command *cobra.Command, bodyInputs []operation.InputSpec, bodyValues map[string]bodyFlagValue, requestFile string) (any, error) {
	if len(bodyInputs) == 0 {
		return nil, nil
	}
	path := strings.TrimSpace(requestFile)
	if path != "" {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("read request file: %v", err), clioutput.ExitUsage, false)
		}
		content = []byte(strings.TrimSpace(string(content)))
		if len(content) == 0 || !json.Valid(content) {
			return nil, clioutput.NewError(clioutput.CodeUsage, "request file must contain valid JSON", clioutput.ExitUsage, false)
		}
		return json.RawMessage(content), nil
	}

	namedInputs := namedBodySpecs(bodyInputs)
	if len(namedInputs) == 0 {
		for _, input := range bodyInputs {
			if input.Required {
				return nil, clioutput.NewError(clioutput.CodeUsage, "required flag --request-file is missing", clioutput.ExitUsage, false)
			}
		}
		return nil, nil
	}

	payload := make(map[string]any, len(namedInputs))
	for _, input := range namedInputs {
		bv := bodyValues[input.Name]
		flagName := operation.EffectiveFlagName(input)
		changed := inputFlagChanged(command, input)
		switch strings.TrimSpace(input.Type) {
		case "int":
			if input.Required && !changed {
				return nil, clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("required flag --%s or --request-file is missing", flagName), clioutput.ExitUsage, false)
			}
			if changed {
				payload[input.Name] = *bv.intVal
			}
		case "bool":
			if input.Required && !changed {
				return nil, clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("required flag --%s or --request-file is missing", flagName), clioutput.ExitUsage, false)
			}
			if changed {
				payload[input.Name] = *bv.boolVal
			}
		default:
			value := strings.TrimSpace(*bv.strVal)
			if input.Required && (!changed || value == "") {
				return nil, clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("required flag --%s or --request-file is missing", flagName), clioutput.ExitUsage, false)
			}
			if changed {
				payload[input.Name] = value
			}
		}
	}
	if len(payload) == 0 {
		return nil, nil
	}
	return payload, nil
}

func methodSupportsJSONBody(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		return true
	default:
		return false
	}
}

func prepareWriteHeaders(command *cobra.Command, spec operation.OperationSpec, options *writeOptions) (map[string]string, error) {
	if spec.Risk == operation.RiskR0 {
		return nil, nil
	}
	if strings.TrimSpace(options.confirmationID) != "" && strings.TrimSpace(options.idempotencyKey) == "" {
		return nil, clioutput.NewError(clioutput.CodeUsage, "--confirmation-id requires --idempotency-key (reuse the key emitted with confirmation_required) / 使用 --confirmation-id 时必须同时复用上次的 --idempotency-key", clioutput.ExitUsage, false)
	}
	if strings.TrimSpace(options.idempotencyKey) == "" {
		options.idempotencyKey = uuid.NewString()
		_ = clioutput.NewEventWriter(command.ErrOrStderr()).Emit(clioutput.Event{
			Event: "idempotency_key", OperationID: spec.ID, Level: "info", Message: options.idempotencyKey,
		})
	}
	if spec.Impact != nil {
		_ = clioutput.NewEventWriter(command.ErrOrStderr()).Emit(clioutput.Event{
			Event: "warning", OperationID: spec.ID, Level: "warning", Message: spec.Impact.Message,
		})
	}
	headers := map[string]string{"Idempotency-Key": options.idempotencyKey, "X-STX-Confirm": "true"}
	if strings.TrimSpace(options.confirmationID) != "" {
		headers["X-STX-Confirmation-ID"] = strings.TrimSpace(options.confirmationID)
	}
	return headers, nil
}

func handleConfirmationError(command *cobra.Command, operationID string, err error, idempotencyKey string) error {
	var apiErr *cliClient.APIError
	if !errors.As(err, &apiErr) || apiErr.ErrorCode != "confirmation_required" || len(apiErr.Data) == 0 {
		return err
	}
	var data struct {
		ConfirmationID string `json:"confirmation_id"`
		RiskLevel      string `json:"risk_level"`
		Impact         string `json:"impact"`
		ExpiresAt      string `json:"expires_at"`
	}
	if decodeErr := json.Unmarshal(apiErr.Data, &data); decodeErr != nil || strings.TrimSpace(data.ConfirmationID) == "" {
		return err
	}
	_ = clioutput.NewEventWriter(command.ErrOrStderr()).Emit(clioutput.Event{
		Event: "confirmation_required", OperationID: operationID, RequestID: apiErr.RequestID, Level: "warning",
		Message: data.Impact, ConfirmationID: data.ConfirmationID, RiskLevel: data.RiskLevel, ExpiresAt: data.ExpiresAt,
		IdempotencyKey: idempotencyKey, NextCommand: confirmationRetryCommand(command, idempotencyKey, data.ConfirmationID),
	})
	return err
}

func confirmationRetryCommand(command *cobra.Command, idempotencyKey, confirmationID string) string {
	if strings.TrimSpace(idempotencyKey) == "" || strings.TrimSpace(confirmationID) == "" {
		return ""
	}
	parts := []string{command.CommandPath()}
	if args := command.Flags().Args(); len(args) > 0 {
		parts = append(parts, args...)
	}
	parts = append(parts, "--confirm", "--idempotency-key", idempotencyKey, "--confirmation-id", confirmationID)
	return strings.Join(parts, " ")
}

func isGeneratedSafetyHeader(name string) bool {
	switch http.CanonicalHeaderKey(strings.TrimSpace(name)) {
	case "Idempotency-Key", "X-Stx-Confirm", "X-Stx-Confirmation-Id":
		return true
	default:
		return false
	}
}

func longDescription(spec operation.OperationSpec) string {
	sections := []string{fmt.Sprintf("Run registered operation %s.", spec.ID)}
	if spec.Impact != nil {
		impact := fmt.Sprintf("Impact:\nRisk level: %s\n%s", spec.Impact.Level, spec.Impact.Message)
		if strings.TrimSpace(spec.Impact.Performance) != "" {
			impact += "\nPerformance: " + spec.Impact.Performance
		}
		sections = append(sections, impact)
	}
	sections = append(sections, "Output example:\n"+spec.OutputExample)
	return strings.Join(sections, "\n\n")
}

func buildRequestPath(command *cobra.Command, spec operation.OperationSpec, pathInputs, queryInputs []operation.InputSpec, queryValues map[string]queryFlagValue, args []string) (string, error) {
	requestPath := spec.Route
	for index, input := range pathInputs {
		requestPath = strings.Replace(requestPath, ":"+input.Name, url.PathEscape(args[index]), 1)
	}

	query := make(url.Values)
	for _, input := range queryInputs {
		changed := inputFlagChanged(command, input)
		flagName := operation.EffectiveFlagName(input)
		flagValue := queryValues[input.Name]
		if input.Repeated {
			values := nonEmptyValues(flagValue.repeated)
			if input.Required && (!changed || len(values) == 0) {
				return "", clioutput.NewError(clioutput.CodeUsage, "required flag --"+flagName+" is missing", clioutput.ExitUsage, false)
			}
			if changed {
				for _, value := range values {
					query.Add(input.Name, value)
				}
			}
			continue
		}
		if strings.TrimSpace(input.Type) == "bool" && flagValue.boolVal != nil {
			if changed {
				query.Set(input.Name, strconv.FormatBool(*flagValue.boolVal))
			}
			continue
		}

		value := strings.TrimSpace(*flagValue.single)
		if input.Required && (!changed || value == "") {
			return "", clioutput.NewError(clioutput.CodeUsage, "required flag --"+flagName+" is missing", clioutput.ExitUsage, false)
		}
		if changed {
			query.Set(input.Name, value)
		}
	}
	if encoded := query.Encode(); encoded != "" {
		requestPath += "?" + encoded
	}
	return requestPath, nil
}

func nonEmptyValues(values *[]string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, 0, len(*values))
	for _, value := range *values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func isLifecycleOperation(spec operation.OperationSpec) bool {
	switch spec.ID {
	case "cluster.start", "cluster.stop", "cluster.restart",
		"cluster.node.start", "cluster.node.stop", "cluster.node.restart":
		return true
	default:
		return false
	}
}

func withLifecycleTimeout(client Client, spec operation.OperationSpec) Client {
	if !isLifecycleOperation(spec) || client == nil {
		return client
	}
	if concrete, ok := client.(*cliClient.Client); ok {
		return concrete.WithTimeout(lifecycleCLITimeout)
	}
	return client
}

func lifecycleBusinessFailure(spec operation.OperationSpec, data any, requestID string) error {
	if !isLifecycleOperation(spec) || data == nil {
		return nil
	}
	payload, ok := data.(map[string]any)
	if !ok {
		return nil
	}
	success, hasSuccess := payload["success"].(bool)
	if !hasSuccess || success {
		return nil
	}
	message, _ := payload["message"].(string)
	if strings.TrimSpace(message) == "" {
		message = "lifecycle operation failed"
	}
	failed := make([]string, 0)
	if rawNodes, ok := payload["node_results"].([]any); ok {
		for _, raw := range rawNodes {
			node, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			nodeSuccess, _ := node["success"].(bool)
			if nodeSuccess {
				continue
			}
			label := fmt.Sprintf("node_id=%v", node["node_id"])
			if host, _ := node["host_name"].(string); strings.TrimSpace(host) != "" {
				label = host
			}
			detail, _ := node["message"].(string)
			if strings.TrimSpace(detail) == "" {
				detail = "failed"
			}
			failed = append(failed, label+": "+detail)
		}
	}
	if len(failed) > 0 {
		message = message + "; " + strings.Join(failed, "; ")
	}
	return &clioutput.CLIError{
		Code:      clioutput.CodeExecution,
		Message:   message,
		ExitCode:  clioutput.ExitExecution,
		RequestID: requestID,
	}
}

func checkCapability(ctx context.Context, client Client, spec operation.OperationSpec) error {
	requestID, capabilities, err := client.Capabilities(ctx)
	if err != nil {
		return err
	}
	for _, remote := range capabilities.Operations {
		if remote.OperationID != spec.ID {
			continue
		}
		if !remote.Allowed {
			message := "operation is not allowed by the remote STX server"
			if remote.DenialCode != "" {
				message += ": " + remote.DenialCode
			}
			return capabilityError(clioutput.CodePermission, message, clioutput.ExitPermission, requestID)
		}
		if remote.Revision < spec.Revision {
			message := fmt.Sprintf("operation revision is incompatible: local=%d remote=%d", spec.Revision, remote.Revision)
			return capabilityError(clioutput.CodeConflict, message, clioutput.ExitConflict, requestID)
		}
		if remote.Mode != string(spec.Mode) {
			message := fmt.Sprintf("operation mode is incompatible: local=%s remote=%s", spec.Mode, remote.Mode)
			return capabilityError(clioutput.CodeConflict, message, clioutput.ExitConflict, requestID)
		}
		return nil
	}
	return capabilityError(clioutput.CodeNotFound, "operation is not supported by the remote STX server: "+spec.ID, clioutput.ExitNotFound, requestID)
}

func capabilityError(code, message string, exitCode clioutput.ExitCode, requestID string) error {
	return &clioutput.CLIError{Code: code, Message: message, ExitCode: exitCode, RequestID: requestID}
}

func inputsAt(spec operation.OperationSpec, location operation.InputLocation) []operation.InputSpec {
	result := make([]operation.InputSpec, 0)
	for _, input := range spec.Input {
		if input.Location == location {
			result = append(result, input)
		}
	}
	return result
}

func noArgs(_ *cobra.Command, args []string) error {
	if len(args) != 0 {
		return clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("accepts 0 arg(s), received %d", len(args)), clioutput.ExitUsage, false)
	}
	return nil
}

func exactArgs(expected int) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) != expected {
			return clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("accepts %d arg(s), received %d", expected, len(args)), clioutput.ExitUsage, false)
		}
		return nil
	}
}

func summarizeDiscovery(data any) {
	summarize := func(row map[string]any) {
		checks, _ := row["config_checks"].([]any)
		status := "ok"
		if len(checks) != 2 {
			status = "unchecked"
		} else {
			for _, raw := range checks {
				check, _ := raw.(map[string]any)
				switch check["status"] {
				case "ok":
				case "warning":
					if status == "ok" {
						status = "warning"
					}
				case "missing":
					if status != "unreadable" {
						status = "missing"
					}
				default:
					status = "unreadable"
				}
			}
		}
		if row != nil {
			row["config_summary"] = status
		}
	}
	if result, ok := data.(map[string]any); ok {
		processes, _ := result["processes"].([]any)
		for _, p := range processes {
			row, _ := p.(map[string]any)
			summarize(row)
		}
		return
	}
	clusters, _ := data.([]any)
	for _, raw := range clusters {
		cluster, _ := raw.(map[string]any)
		for _, role := range []string{"master", "worker", "hybrid"} {
			row, _ := cluster[role].(map[string]any)
			summarize(row)
		}
	}
}

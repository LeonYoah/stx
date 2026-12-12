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

package audit

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRedactYAMLMasksSensitiveKeysAndEmbeddedURLCredentials(t *testing.T) {
	input := `seatunnel:
  engine:
    checkpoint:
      storage:
        plugin-config:
          namespace: /checkpoint
          fs.s3a.access.key: access-id
          fs.s3a.secret.key: secret-key
    telemetry:
      event-report-http:
        url: "http://reader:url-password@example.com/events?token=query-token"
        auth-token: report-token
`
	got := RedactYAML(input)
	for _, secret := range []string{"secret-key", "url-password", "query-token", "report-token"} {
		if strings.Contains(got, secret) {
			t.Fatalf("credential %q remained in redacted yaml:\n%s", secret, got)
		}
	}
	for _, ordinary := range []string{"namespace: /checkpoint", "fs.s3a.access.key: '******'", "url: http://reader:******@example.com/events?token=******"} {
		if !strings.Contains(got, ordinary) {
			t.Fatalf("expected %q in redacted yaml:\n%s", ordinary, got)
		}
	}
}

func TestRedactYAMLFallsBackToTextRedaction(t *testing.T) {
	got := RedactYAML("password=plain-secret\nuser=reader")
	if strings.Contains(got, "plain-secret") || !strings.Contains(got, "password=******") {
		t.Fatalf("unexpected text fallback redaction: %q", got)
	}
}

func TestRestoreMaskedYAMLRestoresByPath(t *testing.T) {
	saved := `seatunnel:
  engine:
    checkpoint:
      storage:
        plugin-config:
          fs.s3a.secret.key: old-secret
          fs.oss.accessKeySecret: oss-secret
`
	incoming := `seatunnel:
  engine:
    checkpoint:
      storage:
        plugin-config:
          fs.s3a.secret.key: "******"
          fs.oss.accessKeySecret: new-oss-secret
`
	restored, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore masked yaml: %v", err)
	}
	var decoded map[string]any
	if err := yaml.Unmarshal([]byte(restored), &decoded); err != nil {
		t.Fatalf("restored yaml is invalid: %v\n%s", err, restored)
	}
	if !strings.Contains(restored, "fs.s3a.secret.key: old-secret") || !strings.Contains(restored, "fs.oss.accessKeySecret: new-oss-secret") {
		t.Fatalf("unexpected restored yaml:\n%s", restored)
	}
}

func TestRestoreMaskedYAMLRejectsMissingOriginalValue(t *testing.T) {
	_, err := RestoreMaskedYAML("seatunnel:\n  engine: {}\n", "seatunnel:\n  engine:\n    password: ******\n")
	if !errors.Is(err, ErrMaskedSecretCannotBeRestored) {
		t.Fatalf("expected ErrMaskedSecretCannotBeRestored, got %v", err)
	}
}

func TestRestoreMaskedYAMLPreservesUnmaskedInputExactly(t *testing.T) {
	input := "seatunnel:\n    engine:\n        password: new-secret\n"
	got, err := RestoreMaskedYAML("", input)
	if err != nil {
		t.Fatalf("restore unmasked input: %v", err)
	}
	if got != input {
		t.Fatalf("expected unmasked input to remain exact, got %q", got)
	}
}

func TestRestoreMaskedYAMLRestoresTextAssignments(t *testing.T) {
	saved := "password=old-secret\napikey=old-api-key\n"
	incoming := "password=******\napikey=******\nuser=reader\n"
	got, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore text assignments: %v", err)
	}
	if got != "password=old-secret\napikey=old-api-key\nuser=reader\n" {
		t.Fatalf("unexpected restored text: %q", got)
	}
}

func TestRedactYAMLPreservesContentExactlyWhenNoSecretIsPresent(t *testing.T) {
	input := "seatunnel:\n    engine:\n        backup-count: 1 # keep\n"
	if got := RedactYAML(input); got != input {
		t.Fatalf("expected secret-free yaml to remain exact, got %q", got)
	}
}

func TestRestoreMaskedYAMLReturnsSavedDocumentForUnchangedRoundTrip(t *testing.T) {
	saved := "seatunnel:\n  engine:\n    password: old-secret # keep\n"
	incoming := RedactYAML(saved)
	restored, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore unchanged round trip: %v", err)
	}
	if restored != saved {
		t.Fatalf("expected unchanged round trip to return saved document exactly, got %q", restored)
	}
}

func TestRestoreMaskedYAMLRestoresEmbeddedURLCredentials(t *testing.T) {
	saved := `seatunnel:
  engine:
    telemetry:
      event-report-http:
        url: http://reader:url-secret@example.com:8080/events?token=query-secret&x=1
`
	incoming := `seatunnel:
  engine:
    telemetry:
      event-report-http:
        url: http://reader:******@example.com:9090/events?token=******&x=2
`
	restored, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore embedded url credentials: %v", err)
	}
	for _, expected := range []string{"reader:url-secret@example.com:9090", "token=query-secret", "x=2"} {
		if !strings.Contains(restored, expected) {
			t.Fatalf("expected %q in restored yaml:\n%s", expected, restored)
		}
	}
}

func TestRestoreMaskedYAMLRestoresUnchangedEmbeddedURLRoundTrip(t *testing.T) {
	saved := "url: http://reader:url-secret@example.com/events?token=query-secret\n"
	restored, err := RestoreMaskedYAML(saved, RedactYAML(saved))
	if err != nil {
		t.Fatalf("restore unchanged embedded url round trip: %v", err)
	}
	if restored != saved {
		t.Fatalf("expected saved document exactly, got %q", restored)
	}
}

func TestRestoreMaskedYAMLRestoresEmbeddedURLCredentialsInTextFallback(t *testing.T) {
	saved := "url = \"http://reader:url-secret@example.com:8080/events?token=query-secret&x=1\""
	incoming := "url = \"http://reader:******@example.com:9090/events?token=******&x=2\""
	restored, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore embedded url credentials in text fallback: %v", err)
	}
	for _, expected := range []string{"reader:url-secret@example.com:9090", "token=query-secret", "x=2"} {
		if !strings.Contains(restored, expected) {
			t.Fatalf("expected %q in restored text: %q", expected, restored)
		}
	}
}

func TestRestoreMaskedYAMLRejectsUnrestorableTextMask(t *testing.T) {
	_, err := RestoreMaskedYAML("message = hello", "message = \"******\"")
	if !errors.Is(err, ErrMaskedSecretCannotBeRestored) {
		t.Fatalf("expected masked restore error, got %v", err)
	}
}

func TestRestoreMaskedYAMLRestoresTripleQuotedHOCONSecret(t *testing.T) {
	saved := "password = \"\"\"line-one\nline-two\"\"\"\nport = 18080"
	incoming := RedactText(saved)
	restored, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore triple quoted hocon secret: %v", err)
	}
	if restored != saved {
		t.Fatalf("expected original triple quoted secret, got %q", restored)
	}
}
func TestRedactYAMLPreservesLaterDocuments(t *testing.T) {
	input := "password: first-secret\n---\nname: second-doc\n"
	got := RedactYAML(input)
	if strings.Contains(got, "first-secret") || !strings.Contains(got, "second-doc") {
		t.Fatalf("expected all yaml documents to survive redaction, got:\n%s", got)
	}
	restored, err := RestoreMaskedYAML(input, got)
	if err != nil {
		t.Fatalf("restore multi-document round trip: %v", err)
	}
	if restored != input {
		t.Fatalf("expected original multi-document yaml, got %q", restored)
	}
}

func TestRedactYAMLMasksURLCredentialsInSequences(t *testing.T) {
	input := "urls:\n  - http://reader:list-secret@example.com/events?token=list-query\n"
	got := RedactYAML(input)
	if strings.Contains(got, "list-secret") || strings.Contains(got, "list-query") {
		t.Fatalf("sequence url credentials remained visible:\n%s", got)
	}
	restored, err := RestoreMaskedYAML(input, got)
	if err != nil {
		t.Fatalf("restore sequence url credentials: %v", err)
	}
	if restored != input {
		t.Fatalf("expected original sequence url, got %q", restored)
	}
}

func TestRedactYAMLMasksSensitiveAliasSourceAndRestoresIt(t *testing.T) {
	input := "credentials: &shared anchored-secret\npassword: *shared\n"
	got := RedactYAML(input)
	if strings.Contains(got, "anchored-secret") {
		t.Fatalf("aliased credential remained visible:\n%s", got)
	}
	restored, err := RestoreMaskedYAML(input, got)
	if err != nil {
		t.Fatalf("restore aliased credential: %v", err)
	}
	if restored != input {
		t.Fatalf("expected original aliased credential, got %q", restored)
	}
}

func TestRedactYAMLPreservesNumericStrings(t *testing.T) {
	input := "id: \"9007199254740993\"\n"
	if got := RedactYAML(input); got != input {
		t.Fatalf("expected numeric string to remain exact, got %q", got)
	}
}

func TestRedactTextDoesNotDropTrailingURLQueryParameters(t *testing.T) {
	input := "url=http://example.com/events?password=query-secret&x=1"
	got := RedactText(input)
	if strings.Contains(got, "query-secret") || !strings.Contains(got, "x=1") {
		t.Fatalf("unexpected query redaction: %q", got)
	}
}

func TestRestoreMaskedYAMLPreservesQuotedPropertiesCredential(t *testing.T) {
	saved := "password=\"quoted-secret\"\n"
	restored, err := RestoreMaskedYAML(saved, RedactText(saved))
	if err != nil {
		t.Fatalf("restore quoted properties credential: %v", err)
	}
	if restored != saved {
		t.Fatalf("expected original quoted credential, got %q", restored)
	}
}

func TestRestoreMaskedYAMLRestoresJvmCredentialAfterInsertedLine(t *testing.T) {
	saved := "-Dpassword=jvm-secret\n"
	incoming := "-Xmx1g\n-Dpassword=******\n"
	restored, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore shifted jvm credential: %v", err)
	}
	if !strings.Contains(restored, "-Dpassword=jvm-secret") {
		t.Fatalf("expected restored jvm credential, got %q", restored)
	}
}
func TestRedactTextMasksAmpersandsInsideUnquotedCredential(t *testing.T) {
	got := RedactText("password=alpha&beta\nurl=http://example.com?password=query-secret&x=1")
	if strings.Contains(got, "alpha") || strings.Contains(got, "beta") || strings.Contains(got, "query-secret") {
		t.Fatalf("credential fragments remained visible: %q", got)
	}
	if !strings.Contains(got, "x=1") {
		t.Fatalf("trailing url query parameter was dropped: %q", got)
	}
}

func TestRedactYAMLUsesASTForMixedMappingAndSequenceDocuments(t *testing.T) {
	input := "credentials: &shared anchored-secret\npassword: *shared\n---\n- name: worker\n"
	got := RedactYAML(input)
	if strings.Contains(got, "anchored-secret") {
		t.Fatalf("mixed yaml documents exposed aliased credential:\n%s", got)
	}
	if !strings.Contains(got, "name: worker") {
		t.Fatalf("sequence document was not preserved:\n%s", got)
	}
	restored, err := RestoreMaskedYAML(input, got)
	if err != nil {
		t.Fatalf("restore mixed yaml documents: %v", err)
	}
	if restored != input {
		t.Fatalf("expected original mixed yaml documents, got %q", restored)
	}
}
func TestRestoreMaskedYAMLPreservesRepeatedJvmCredentialOrder(t *testing.T) {
	saved := "-Dpassword=first-secret\n-Dpassword=second-secret\n"
	incoming := "-Xmx1g\n-Dpassword=******\n-Dpassword=******\n"
	restored, err := RestoreMaskedYAML(saved, incoming)
	if err != nil {
		t.Fatalf("restore repeated jvm credentials: %v", err)
	}
	if !strings.Contains(restored, "-Dpassword=first-secret") || !strings.Contains(restored, "-Dpassword=second-secret") {
		t.Fatalf("repeated jvm credentials were not preserved in order: %q", restored)
	}
}

func TestRestoreMaskedYAMLRejectsPartialRepeatedCredentialRoundTrip(t *testing.T) {
	saved := "-Dpassword=first-secret\n-Dpassword=second-secret\n"
	incoming := "-Dpassword=******\n"
	_, err := RestoreMaskedYAML(saved, incoming)
	if !errors.Is(err, ErrMaskedSecretCannotBeRestored) {
		t.Fatalf("expected ambiguous repeated credential restore to fail, got %v", err)
	}
}
func TestRestoreMaskedYAMLRejectsReorderedDocumentsInsteadOfSwappingCredentials(t *testing.T) {
	saved := "name: first\npassword: first-secret\n---\nname: second\npassword: second-secret\n"
	firstRedacted := RedactYAML("name: first\npassword: first-secret\n")
	secondRedacted := RedactYAML("name: second\npassword: second-secret\n")
	incoming := secondRedacted + "---\n" + firstRedacted
	_, err := RestoreMaskedYAML(saved, incoming)
	if !errors.Is(err, ErrMaskedSecretCannotBeRestored) {
		t.Fatalf("expected reordered documents to be rejected, got %v", err)
	}
}

func TestRestoreMaskedYAMLRejectsRemovedMaskedSequenceItem(t *testing.T) {
	saved := "urls:\n  - http://reader:first-secret@example.com\n  - http://reader:second-secret@example.com\n"
	incoming := "urls:\n  - http://reader:******@example.com\n"
	_, err := RestoreMaskedYAML(saved, incoming)
	if !errors.Is(err, ErrMaskedSecretCannotBeRestored) {
		t.Fatalf("expected removed masked sequence item to be rejected, got %v", err)
	}
}

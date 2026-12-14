package apicontract

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const sampleOpenAPI3 = `openapi: 3.0.3
info:
  title: Agent API
  version: 1.0.0
paths:
  /api/sessions:
    get:
      operationId: listSessions
      tags: [sessions]
      responses:
        '200':
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/SessionList'
    post:
      operationId: createSession
      tags: [sessions]
      requestBody:
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/CreateSessionRequest'
      responses:
        '201':
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Session'
  /api/sessions/{sessionId}:
    get:
      operationId: getSession
      tags: [sessions]
  /api/debug/replay:
    post:
      operationId: debugReplay
      tags: [debug, admin]
      security:
        - ApiKeyAuth: []
`

const sampleSmithyAST2 = `{
  "smithy": "2.0",
  "shapes": {
    "com.example.agent#AgentService": {
      "type": "service",
      "version": "2026-12-01",
      "operations": [
        {"target": "com.example.agent#GetSession"},
        {"target": "com.example.agent#DebugReplay"}
      ]
    },
    "com.example.agent#GetSession": {
      "type": "operation",
      "input": {"target": "com.example.agent#GetSessionInput"},
      "output": {"target": "com.example.agent#GetSessionOutput"},
      "traits": {
        "smithy.api#http": {"method": "GET", "uri": "/api/sessions/{id}"},
        "smithy.api#tags": ["sessions"]
      }
    },
    "com.example.agent#DebugReplay": {
      "type": "operation",
      "traits": {
        "smithy.api#http": {"method": "POST", "uri": "/api/debug/replay"},
        "smithy.api#tags": ["admin", "debug"],
        "smithy.api#auth": ["smithy.api#httpBearerAuth"]
      }
    }
  }
}`

func TestLoadSpecOpenAPIAndSmithy(t *testing.T) {
	oaSvc, err := LoadSpec("agent/openapi.yaml", []byte(sampleOpenAPI3), "", "agent")
	require.NoError(t, err)
	require.Equal(t, ServiceID("agent"), oaSvc.ID)
	require.Equal(t, FormatOpenAPI3, oaSvc.Source.Format)
	require.NotEmpty(t, oaSvc.Source.Digest)
	require.Len(t, oaSvc.Operations, 4)

	smithySvc, err := LoadSpec("agent/model.json", []byte(sampleSmithyAST2), "", "")
	require.NoError(t, err)
	require.Equal(t, ServiceID("AgentService"), smithySvc.ID)
	require.Equal(t, FormatSmithyAST2, smithySvc.Source.Format)
	require.Len(t, smithySvc.Operations, 2)
	require.Equal(t, "/api/debug/replay", smithySvc.Operations[0].Path)
	require.Equal(t, []string{"admin", "debug"}, smithySvc.Operations[0].Tags)
	require.Equal(t, []string{"smithy.api#httpBearerAuth"}, smithySvc.Operations[0].Auth)
	require.Equal(t, "GetSessionInput", smithySvc.Operations[1].InputShape)
	require.Equal(t, "GetSessionOutput", smithySvc.Operations[1].OutputShape)
}

func TestLoadSpecSwagger2(t *testing.T) {
	swagger := `swagger: "2.0"
basePath: /v1
info:
  title: Legacy API
  version: 0.1.0
paths:
  /health:
    get:
      operationId: healthCheck
      responses:
        "200":
          schema:
            $ref: "#/definitions/Health"
`
	svc, err := LoadSpec("swagger.yaml", []byte(swagger), "", "legacy")
	require.NoError(t, err)
	require.Equal(t, FormatSwagger2, svc.Source.Format)
	require.Len(t, svc.Operations, 1)
	require.Equal(t, "/v1/health", svc.Operations[0].Path)
	require.Equal(t, "Health", svc.Operations[0].OutputShape)
}

func TestCanonicalPath(t *testing.T) {
	require.Equal(t, "/api/sessions/{*}", CanonicalPath("/api/sessions/{sessionId}"))
	require.Equal(t, "/api/sessions/{*}", CanonicalPath("/api/sessions/:id"))
	require.Equal(t, "/api/sessions/{*}", CanonicalPath("/api/sessions/${id}?expand=true"))
	require.Equal(t, "/api/sessions/{*}/runs", CanonicalPath("api/sessions/*/runs/"))
	require.Equal(t, "/", CanonicalPath("/"))
	require.Equal(t, "", CanonicalPath(""))
}

func TestParseBundle(t *testing.T) {
	raw := `{"schema":"overtruss/api-contract/v1","observations":[{"language":"typescript","file":"packages/platform-api/src/client.ts","line":12,"transport":"apiFetch","method":"GET","path":"/api/sessions"}]}`
	b, err := ParseBundle([]byte(raw))
	require.NoError(t, err)
	require.Len(t, b.Observations, 1)
	require.Equal(t, LangTypeScript, b.Observations[0].Language)

	_, err = ParseBundle([]byte(`{"schema":"wrong/v1"}`))
	require.Error(t, err)
}

func TestEvaluateFrontDoorRouteParityAndAllowedCallers(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "smithy-model.json")
	require.NoError(t, os.WriteFile(specPath, []byte(sampleSmithyAST2), 0o600))

	policyYAML := `schema: overtruss/api-policy/v1
services:
  agent:
    specs:
      - format: smithy-ast-2
        path: smithy-model.json
    front_door:
      allowed_paths:
        - packages/platform-api/**
        - packages/agent-runtime/**
    access_rules:
      - match:
          tags: [admin]
        allow_callers:
          - packages/agent-runtime/src/debug/**
      - match:
          path_prefix: /api/debug/
        allow_callers:
          - packages/agent-runtime/src/debug/**
`
	policyPath := filepath.Join(dir, "contracts.yml")
	require.NoError(t, os.WriteFile(policyPath, []byte(policyYAML), 0o600))

	policy, err := ParsePolicyFile(policyPath)
	require.NoError(t, err)

	observations := []Observation{
		{
			Language:  LangTypeScript,
			File:      "packages/platform-api/src/session-client.ts",
			Line:      10,
			Transport: "apiFetch",
			Method:    "GET",
			Path:      "/api/sessions/${sessionId}",
		},
		{
			Language:  LangTypeScript,
			File:      "packages/agent-runtime/src/debug/replay.ts",
			Line:      22,
			Transport: "apiFetch",
			Method:    "POST",
			Path:      "/api/debug/replay",
		},
		{
			Language:  LangTypeScript,
			File:      "apps/chat/src/ChatPanel.tsx",
			Line:      44,
			Transport: "fetch",
			Method:    "GET",
			Path:      "/api/sessions/${id}",
		},
		{
			Language:  LangTypeScript,
			File:      "packages/platform-api/src/session-client.ts",
			Line:      55,
			Transport: "apiFetch",
			Method:    "DELETE",
			Path:      "/api/sessions/${id}",
		},
		{
			Language:  LangTypeScript,
			File:      "packages/platform-api/src/client.ts",
			Line:      70,
			Transport: "apiFetch",
			Method:    "POST",
			Path:      "/api/debug/replay",
		},
	}

	eval, err := Evaluate(dir, policy, observations, nil)
	require.NoError(t, err)
	require.Len(t, eval.Services, 1)

	rules := make([]string, 0, len(eval.Findings))
	for _, f := range eval.Findings {
		rules = append(rules, f.Rule)
	}
	require.Contains(t, rules, RuleFrontDoorOnly)
	require.Contains(t, rules, RuleRouteParity)
	require.Contains(t, rules, RuleAllowedCallers)
	require.Len(t, eval.Findings, 4)

	_, err = ParsePolicy([]byte("schema: bad"))
	require.Error(t, err)
}

func TestInteractionScopesAndPolicyValidation(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "smithy-model.json")
	require.NoError(t, os.WriteFile(specPath, []byte(sampleSmithyAST2), 0o600))

	policyYAML := `schema: overtruss/api-policy/v1
scopes:
  front_door:
    paths:
      - packages/platform-api/**
      - packages/agent-runtime/**
    exclude:
      - packages/agent-runtime/src/debug/**
  debugger_api:
    paths:
      - packages/agent-runtime/src/debug/**
  design_system:
    paths:
      - packages/design-system/**
services:
  agent:
    specs:
      - format: smithy-ast-2
        path: smithy-model.json
    surfaces:
      public:
        tags: [sessions]
      debug:
        path_prefix: /api/debug/
        tags: [debug]
    front_door:
      allowed_scopes: [front_door, debugger_api]
interactions:
  front_door:
    may_call:
      - service: agent
        surfaces: [public]
  debugger_api:
    may_call:
      - service: agent
        surfaces: [public, debug]
  design_system:
    may_call: []
`
	policy, err := ParsePolicy([]byte(policyYAML))
	require.NoError(t, err)
	require.NoError(t, ValidatePolicy(policy))

	observations := []Observation{
		{
			Language:  LangTypeScript,
			File:      "packages/platform-api/src/session-client.ts",
			Line:      10,
			Transport: "apiFetch",
			Method:    "GET",
			Path:      "/api/sessions/${id}",
		},
		{
			Language:  LangTypeScript,
			File:      "packages/agent-runtime/src/debug/replay.ts",
			Line:      15,
			Transport: "apiFetch",
			Method:    "POST",
			Path:      "/api/debug/replay",
		},
		{
			Language:  LangTypeScript,
			File:      "packages/platform-api/src/client.ts",
			Line:      25,
			Transport: "apiFetch",
			Method:    "POST",
			Path:      "/api/debug/replay",
		},
		{
			Language:  LangTypeScript,
			File:      "packages/design-system/src/Button.tsx",
			Line:      33,
			Transport: "fetch",
			Method:    "GET",
			Path:      "/api/sessions/${id}",
		},
	}

	eval, err := Evaluate(dir, policy, observations, nil)
	require.NoError(t, err)

	var interactionViolations []Finding
	var frontDoorViolations []Finding
	for _, f := range eval.Findings {
		switch f.Rule {
		case RuleInteractionScope:
			interactionViolations = append(interactionViolations, f)
		case RuleFrontDoorOnly:
			frontDoorViolations = append(frontDoorViolations, f)
		}
	}
	require.Len(t, interactionViolations, 2)
	require.Equal(t, "packages/design-system/src/Button.tsx", interactionViolations[0].File)
	require.Equal(t, "packages/platform-api/src/client.ts", interactionViolations[1].File)
	require.Len(t, frontDoorViolations, 1)
	require.Equal(t, "packages/design-system/src/Button.tsx", frontDoorViolations[0].File)

	invalidScope := `schema: overtruss/api-policy/v1
scopes:
  ui: { paths: ["apps/**"] }
services:
  agent:
    front_door:
      allowed_scopes: [missing_scope]
`
	_, err = ParsePolicy([]byte(invalidScope))
	require.ErrorContains(t, err, "unknown scope")

	invalidSurface := `schema: overtruss/api-policy/v1
scopes:
  ui: { paths: ["apps/**"] }
services:
  agent:
    surfaces:
      public: { tags: [sessions] }
interactions:
  ui:
    may_call:
      - service: agent
        surfaces: [nonexistent]
`
	_, err = ParsePolicy([]byte(invalidSurface))
	require.ErrorContains(t, err, "unknown surface")
}

func TestLoadSpecProtobufAndGoRouteExtraction(t *testing.T) {
	protoSrc := `syntax = "proto3";
package example.billing.v1;

// Billing API contract
service BillingService {
  rpc GetInvoice(GetInvoiceRequest) returns (GetInvoiceResponse) {
    option (google.api.http) = {
      get: "/api/billing/invoices/{id}"
    };
  }
  rpc StreamCharges(StreamChargesRequest) returns (stream ChargeEvent);
}
`
	svc, err := LoadSpec("billing.proto", []byte(protoSrc), "", "")
	require.NoError(t, err)
	require.Equal(t, FormatProtobuf, svc.Source.Format)
	require.Equal(t, ServiceID("BillingService"), svc.ID)
	require.Len(t, svc.Operations, 2)
	require.Equal(t, ProtocolHTTP, svc.Operations[0].Protocol)
	require.Equal(t, "GET", svc.Operations[0].Method)
	require.Equal(t, "/api/billing/invoices/{id}", svc.Operations[0].Path)
	require.Equal(t, ProtocolRPC, svc.Operations[1].Protocol)
	require.Equal(t, "/example.billing.v1.BillingService/StreamCharges", svc.Operations[1].Path)

	goDir := t.TempDir()
	goSrc := `package server

import "net/http"

func register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sessions/{id}", nil)
	mux.HandleFunc("/api/health", nil)
}
`
	require.NoError(t, os.WriteFile(filepath.Join(goDir, "routes.go"), []byte(goSrc), 0o600))
	extracted, err := ExtractGoRoutes(goDir, "agent")
	require.NoError(t, err)
	require.Equal(t, FormatExtracted, extracted.Source.Format)
	require.Len(t, extracted.Operations, 2)
	require.Equal(t, "/api/health", extracted.Operations[0].Path)
	require.Equal(t, "ANY", extracted.Operations[0].Method)
	require.Equal(t, "/api/sessions/{id}", extracted.Operations[1].Path)
	require.Equal(t, "GET", extracted.Operations[1].Method)

	specDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(specDir, "agent.json"), []byte(sampleSmithyAST2), 0o600))
	pol, err := ParsePolicy([]byte("schema: overtruss/api-policy/v1\nservices:\n  agent:\n    specs:\n      - format: smithy-ast-2\n        path: agent.json\n"))
	require.NoError(t, err)
	eval, err := Evaluate(specDir, pol, nil, []Service{extracted})
	require.NoError(t, err)
	require.Len(t, eval.Findings, 1)
	require.Equal(t, RuleShadowRoutes, eval.Findings[0].Rule)
	require.Contains(t, eval.Findings[0].Message, "/api/health")
}

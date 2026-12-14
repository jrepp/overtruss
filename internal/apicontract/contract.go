// Package apicontract normalizes multi-spec service APIs (OpenAPI 3, Swagger 2,
// Smithy JSON AST 2) and consumer call observations into the canonical
// overtruss/api-contract/v1 representation and evaluates cross-boundary policy
// rules (front-door access, route parity, and caller-area restrictions).
package apicontract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ContractSchema identifies the canonical API contract IR document.
	ContractSchema = "overtruss/api-contract/v1"
	// PolicySchema identifies the repository boundary policy file.
	PolicySchema = "overtruss/api-policy/v1"
)

// SpecFormat names the source IDL or specification format of a contract.
type SpecFormat string

const (
	FormatOpenAPI3   SpecFormat = "openapi-3"
	FormatSwagger2   SpecFormat = "swagger-2"
	FormatSmithyAST2 SpecFormat = "smithy-ast-2"
	FormatProtobuf   SpecFormat = "protobuf"
	FormatExtracted  SpecFormat = "extracted"
)

// Protocol names the transport protocol of an operation.
type Protocol string

const (
	ProtocolHTTP Protocol = "http"
	ProtocolRPC  Protocol = "rpc"
)

// Language names the source language of a consumer or provider observation.
type Language string

const (
	LangTypeScript Language = "typescript"
	LangJavaScript Language = "javascript"
	LangGo         Language = "go"
	LangJava       Language = "java"
	LangKotlin     Language = "kotlin"
	LangRust       Language = "rust"
)

// ServiceID is the stable identifier of a service in a contract or policy.
type ServiceID string

// OperationID is the stable identifier of an operation within a service.
type OperationID string

// Bundle is the canonical overtruss/api-contract/v1 JSON document.
type Bundle struct {
	Schema       string        `json:"schema"`
	Services     []Service     `json:"services,omitempty"`
	Observations []Observation `json:"observations,omitempty"`
}

// Source records the provenance of a declared or extracted service contract.
type Source struct {
	Format SpecFormat `json:"format"`
	Path   string     `json:"path"`
	Digest string     `json:"digest,omitempty"`
}

// Service describes one service's declared operations.
type Service struct {
	ID         ServiceID   `json:"id"`
	Title      string      `json:"title,omitempty"`
	Version    string      `json:"version,omitempty"`
	Source     Source      `json:"source"`
	Operations []Operation `json:"operations"`
}

// Operation describes one normalized HTTP or RPC endpoint.
type Operation struct {
	ID          OperationID `json:"id"`
	Protocol    Protocol    `json:"protocol"`
	Method      string      `json:"method"`
	Path        string      `json:"path"`
	Tags        []string    `json:"tags,omitempty"`
	InputShape  string      `json:"input_shape,omitempty"`
	OutputShape string      `json:"output_shape,omitempty"`
	Auth        []string    `json:"auth,omitempty"`
}

// Observation records one static API call site extracted from a consumer.
type Observation struct {
	Language  Language  `json:"language"`
	File      string    `json:"file"`
	Line      int       `json:"line"`
	Service   ServiceID `json:"service,omitempty"`
	Transport string    `json:"transport"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Dynamic   bool      `json:"dynamic,omitempty"`
	Validated bool      `json:"validated,omitempty"`
}

// ParseBundle decodes a canonical overtruss/api-contract/v1 JSON document.
func ParseBundle(data []byte) (Bundle, error) {
	var b Bundle
	if err := json.Unmarshal(data, &b); err != nil {
		return Bundle{}, fmt.Errorf("apicontract: parse bundle: %w", err)
	}
	if b.Schema != ContractSchema {
		return Bundle{}, fmt.Errorf("apicontract: unsupported bundle schema %q (expected %q)", b.Schema, ContractSchema)
	}
	return b, nil
}

// LoadSpecFile reads a specification file from disk and normalizes it into a
// Service. When format is empty, the format is detected from the file contents.
func LoadSpecFile(path string, format SpecFormat, serviceID ServiceID) (Service, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Service{}, fmt.Errorf("apicontract: read spec %s: %w", path, err)
	}
	svc, err := LoadSpec(path, data, format, serviceID)
	if err != nil {
		return Service{}, err
	}
	return svc, nil
}

// LoadSpec normalizes raw spec bytes into a Service. When format is empty, the
// format is inferred from top-level keys (smithy, openapi, swagger).
func LoadSpec(path string, data []byte, format SpecFormat, serviceID ServiceID) (Service, error) {
	detected := format
	if detected == "" {
		var err error
		detected, err = detectSpecFormat(data)
		if err != nil {
			return Service{}, fmt.Errorf("apicontract: detect format for %s: %w", path, err)
		}
	}
	var svc Service
	var err error
	switch detected {
	case FormatOpenAPI3, FormatSwagger2:
		svc, err = loadOpenAPI(path, data, detected)
	case FormatSmithyAST2:
		svc, err = loadSmithyAST(path, data)
	case FormatProtobuf:
		svc, err = loadProto(path, data)
	default:
		return Service{}, fmt.Errorf("apicontract: unsupported spec format %q", detected)
	}
	if err != nil {
		return Service{}, err
	}
	if serviceID != "" {
		svc.ID = serviceID
	}
	if svc.ID == "" {
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		svc.ID = ServiceID(base)
	}
	sum := sha256.Sum256(data)
	svc.Source.Digest = "sha256:" + hex.EncodeToString(sum[:])
	return svc, nil
}

// CanonicalPath normalizes an HTTP path template so parameter styles across
// OpenAPI ({id}), Gin/Express (:id), and TypeScript template literals (${id})
// compare identically as {*}. Query strings and trailing slashes are stripped.
func CanonicalPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if idx := strings.IndexAny(trimmed, "?#"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" {
			continue
		}
		if isPathParam(seg) {
			out = append(out, "{*}")
		} else {
			out = append(out, seg)
		}
	}
	if len(out) == 0 {
		return "/"
	}
	return "/" + strings.Join(out, "/")
}

func isPathParam(seg string) bool {
	if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
		return true
	}
	if strings.HasPrefix(seg, "${") && strings.HasSuffix(seg, "}") {
		return true
	}
	if strings.HasPrefix(seg, ":") && len(seg) > 1 {
		return true
	}
	return seg == "*"
}

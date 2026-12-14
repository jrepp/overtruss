package apicontract

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type formatProbe struct {
	Smithy  string `yaml:"smithy" json:"smithy"`
	OpenAPI string `yaml:"openapi" json:"openapi"`
	Swagger string `yaml:"swagger" json:"swagger"`
}

func detectSpecFormat(data []byte) (SpecFormat, error) {
	if looksLikeProto(string(data)) {
		return FormatProtobuf, nil
	}
	var probe formatProbe
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return "", fmt.Errorf("parse spec header: %w", err)
	}
	switch {
	case probe.Smithy != "":
		return FormatSmithyAST2, nil
	case probe.OpenAPI != "":
		return FormatOpenAPI3, nil
	case probe.Swagger != "":
		return FormatSwagger2, nil
	default:
		return "", fmt.Errorf("unrecognized spec (expected smithy, openapi, swagger, or protobuf)")
	}
}

type openAPIDoc struct {
	OpenAPI  string                            `yaml:"openapi"`
	Swagger  string                            `yaml:"swagger"`
	BasePath string                            `yaml:"basePath"`
	Info     openAPIInfo                       `yaml:"info"`
	Paths    map[string]map[string]openAPIOper `yaml:"paths"`
}

type openAPIInfo struct {
	Title   string `yaml:"title"`
	Version string `yaml:"version"`
}

type openAPIOper struct {
	OperationID string              `yaml:"operationId"`
	Tags        []string            `yaml:"tags"`
	RequestBody *openAPIRequestBody `yaml:"requestBody"`
	Responses   map[string]openAPIResp
	Security    []map[string][]string `yaml:"security"`
}

type openAPIRequestBody struct {
	Content map[string]openAPIMedia `yaml:"content"`
}

type openAPIResp struct {
	Schema  *openAPISchema          `yaml:"schema"`
	Content map[string]openAPIMedia `yaml:"content"`
}

type openAPIMedia struct {
	Schema *openAPISchema `yaml:"schema"`
}

type openAPISchema struct {
	Ref string `yaml:"$ref"`
}

func loadOpenAPI(specPath string, data []byte, format SpecFormat) (Service, error) {
	var doc openAPIDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Service{}, fmt.Errorf("apicontract: parse openapi %s: %w", specPath, err)
	}
	if doc.OpenAPI == "" && doc.Swagger == "" {
		return Service{}, fmt.Errorf("apicontract: %s missing openapi or swagger version", specPath)
	}
	actualFormat := format
	if doc.Swagger != "" {
		actualFormat = FormatSwagger2
	} else if doc.OpenAPI != "" {
		actualFormat = FormatOpenAPI3
	}
	ops := make([]Operation, 0)
	for rawPath, methods := range doc.Paths {
		fullPath := joinBasePath(doc.BasePath, rawPath)
		for method, oper := range methods {
			verb := strings.ToUpper(strings.TrimSpace(method))
			if !isHTTPMethod(verb) {
				continue
			}
			opID := OperationID(oper.OperationID)
			if opID == "" {
				opID = OperationID(verb + " " + fullPath)
			}
			ops = append(ops, Operation{
				ID:          opID,
				Protocol:    ProtocolHTTP,
				Method:      verb,
				Path:        fullPath,
				Tags:        sortedCopy(oper.Tags),
				InputShape:  openAPIInputShape(oper.RequestBody),
				OutputShape: openAPIOutputShape(oper.Responses),
				Auth:        openAPIAuthNames(oper.Security),
			})
		}
	}
	sortOperations(ops)
	return Service{
		Title:      doc.Info.Title,
		Version:    doc.Info.Version,
		Source:     Source{Format: actualFormat, Path: filepath.ToSlash(specPath)},
		Operations: ops,
	}, nil
}

func joinBasePath(basePath, rawPath string) string {
	base := strings.TrimRight(strings.TrimSpace(basePath), "/")
	if base == "" || base == "/" {
		return rawPath
	}
	if strings.HasPrefix(rawPath, "/") {
		return base + rawPath
	}
	return base + "/" + rawPath
}

func isHTTPMethod(verb string) bool {
	switch verb {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		return true
	default:
		return false
	}
}

func openAPIInputShape(body *openAPIRequestBody) string {
	if body == nil {
		return ""
	}
	if media, ok := body.Content["application/json"]; ok && media.Schema != nil {
		return refName(media.Schema.Ref)
	}
	for _, media := range body.Content {
		if media.Schema != nil && media.Schema.Ref != "" {
			return refName(media.Schema.Ref)
		}
	}
	return ""
}

func openAPIOutputShape(responses map[string]openAPIResp) string {
	for _, code := range []string{"200", "201", "202"} {
		resp, ok := responses[code]
		if !ok {
			continue
		}
		if resp.Schema != nil && resp.Schema.Ref != "" {
			return refName(resp.Schema.Ref)
		}
		if media, ok := resp.Content["application/json"]; ok && media.Schema != nil {
			return refName(media.Schema.Ref)
		}
	}
	return ""
}

func openAPIAuthNames(security []map[string][]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, entry := range security {
		for scheme := range entry {
			if !seen[scheme] {
				seen[scheme] = true
				out = append(out, scheme)
			}
		}
	}
	sort.Strings(out)
	return out
}

func refName(ref string) string {
	if ref == "" {
		return ""
	}
	if idx := strings.LastIndex(ref, "/"); idx >= 0 {
		return ref[idx+1:]
	}
	return ref
}

type smithyModel struct {
	Smithy string                 `json:"smithy"`
	Shapes map[string]smithyShape `json:"shapes"`
}

type smithyShape struct {
	Type       string                     `json:"type"`
	Version    string                     `json:"version"`
	Operations []smithyTarget             `json:"operations"`
	Resources  []smithyTarget             `json:"resources"`
	Input      *smithyTarget              `json:"input"`
	Output     *smithyTarget              `json:"output"`
	Traits     map[string]json.RawMessage `json:"traits"`
}

type smithyTarget struct {
	Target string `json:"target"`
}

type smithyHTTPTrait struct {
	Method string `json:"method"`
	URI    string `json:"uri"`
}

func loadSmithyAST(specPath string, data []byte) (Service, error) {
	var model smithyModel
	if err := json.Unmarshal(data, &model); err != nil {
		return Service{}, fmt.Errorf("apicontract: parse smithy AST %s: %w", specPath, err)
	}
	if model.Smithy == "" {
		return Service{}, fmt.Errorf("apicontract: %s missing smithy version", specPath)
	}
	svcShapeID, svcShape := findPrimarySmithyService(model.Shapes)
	opTargets := collectSmithyOperationTargets(model.Shapes, svcShape)
	ops := make([]Operation, 0, len(opTargets))
	for _, target := range opTargets {
		shape, ok := model.Shapes[target]
		if !ok || shape.Type != "operation" {
			continue
		}
		ops = append(ops, smithyOperationFromShape(target, shape))
	}
	sortOperations(ops)
	svcID := ServiceID(smithyShortName(svcShapeID))
	return Service{
		ID:         svcID,
		Title:      smithyShortName(svcShapeID),
		Version:    svcShape.Version,
		Source:     Source{Format: FormatSmithyAST2, Path: filepath.ToSlash(specPath)},
		Operations: ops,
	}, nil
}

func findPrimarySmithyService(shapes map[string]smithyShape) (string, smithyShape) {
	names := make([]string, 0)
	for id, s := range shapes {
		if s.Type == "service" {
			names = append(names, id)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "", smithyShape{}
	}
	return names[0], shapes[names[0]]
}

func collectSmithyOperationTargets(shapes map[string]smithyShape, svc smithyShape) []string {
	seen := map[string]bool{}
	var targets []string
	addOp := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			targets = append(targets, id)
		}
	}
	for _, op := range svc.Operations {
		addOp(op.Target)
	}
	var walkResource func(resID string)
	walkResource = func(resID string) {
		res, ok := shapes[resID]
		if !ok || res.Type != "resource" {
			return
		}
		for _, op := range res.Operations {
			addOp(op.Target)
		}
		for _, child := range res.Resources {
			walkResource(child.Target)
		}
	}
	for _, res := range svc.Resources {
		walkResource(res.Target)
	}
	if len(targets) == 0 {
		for id, s := range shapes {
			if s.Type == "operation" {
				addOp(id)
			}
		}
	}
	sort.Strings(targets)
	return targets
}

func smithyOperationFromShape(shapeID string, shape smithyShape) Operation {
	op := Operation{
		ID:       OperationID(shapeID),
		Protocol: ProtocolRPC,
		Method:   "RPC",
		Path:     "/" + smithyShortName(shapeID),
	}
	if rawHTTP, ok := shape.Traits["smithy.api#http"]; ok {
		var ht smithyHTTPTrait
		if err := json.Unmarshal(rawHTTP, &ht); err == nil && ht.URI != "" {
			op.Protocol = ProtocolHTTP
			op.Method = strings.ToUpper(strings.TrimSpace(ht.Method))
			op.Path = ht.URI
		}
	}
	if rawTags, ok := shape.Traits["smithy.api#tags"]; ok {
		var tags []string
		if err := json.Unmarshal(rawTags, &tags); err == nil {
			op.Tags = sortedCopy(tags)
		}
	}
	if rawAuth, ok := shape.Traits["smithy.api#auth"]; ok {
		var auth []string
		if err := json.Unmarshal(rawAuth, &auth); err == nil {
			op.Auth = sortedCopy(auth)
		}
	}
	if shape.Input != nil {
		op.InputShape = smithyShortName(shape.Input.Target)
	}
	if shape.Output != nil {
		op.OutputShape = smithyShortName(shape.Output.Target)
	}
	return op
}

func smithyShortName(shapeID string) string {
	if idx := strings.LastIndex(shapeID, "#"); idx >= 0 {
		return shapeID[idx+1:]
	}
	return shapeID
}

func sortOperations(ops []Operation) {
	sort.Slice(ops, func(i, j int) bool {
		if ops[i].Path != ops[j].Path {
			return ops[i].Path < ops[j].Path
		}
		if ops[i].Method != ops[j].Method {
			return ops[i].Method < ops[j].Method
		}
		return ops[i].ID < ops[j].ID
	})
}

func sortedCopy(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

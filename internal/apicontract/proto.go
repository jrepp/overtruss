package apicontract

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	protoPackageRe = regexp.MustCompile(`(?m)^\s*package\s+([A-Za-z0-9_.]+)\s*;`)
	protoServiceRe = regexp.MustCompile(`service\s+([A-Za-z_][A-Za-z0-9_]*)\s*\{`)
	protoRPCRe     = regexp.MustCompile(`rpc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(\s*(?:stream\s+)?([A-Za-z0-9_.]+)\s*\)\s*returns\s*\(\s*(?:stream\s+)?([A-Za-z0-9_.]+)\s*\)\s*(;|\{)`)
	protoHTTPRe    = regexp.MustCompile(`\b(get|post|put|patch|delete)\s*:\s*"([^"]+)"`)
)

func looksLikeProto(text string) bool {
	return strings.Contains(text, "syntax") && (strings.Contains(text, "service ") || strings.Contains(text, "message ")) ||
		protoServiceRe.MatchString(text)
}

func loadProto(specPath string, data []byte) (Service, error) {
	cleaned := stripProtoComments(string(data))
	pkgName := ""
	if m := protoPackageRe.FindStringSubmatch(cleaned); len(m) == 2 {
		pkgName = m[1]
	}
	svcMatches := protoServiceRe.FindAllStringSubmatchIndex(cleaned, -1)
	if len(svcMatches) == 0 {
		return Service{}, fmt.Errorf("apicontract: %s declares no protobuf service", specPath)
	}
	var primaryName string
	var ops []Operation
	for _, idx := range svcMatches {
		svcName := cleaned[idx[2]:idx[3]]
		if primaryName == "" {
			primaryName = svcName
		}
		braceStart := idx[1] - 1
		body, ok := extractBraceBlock(cleaned, braceStart)
		if !ok {
			return Service{}, fmt.Errorf("apicontract: %s has unterminated service %s", specPath, svcName)
		}
		ops = append(ops, parseProtoServiceRPCs(pkgName, svcName, body)...)
	}
	sortOperations(ops)
	return Service{
		ID:         ServiceID(primaryName),
		Title:      primaryName,
		Source:     Source{Format: FormatProtobuf, Path: filepath.ToSlash(specPath)},
		Operations: ops,
	}, nil
}

func parseProtoServiceRPCs(pkgName, svcName, body string) []Operation {
	matches := protoRPCRe.FindAllStringSubmatchIndex(body, -1)
	ops := make([]Operation, 0, len(matches))
	qualSvc := svcName
	if pkgName != "" {
		qualSvc = pkgName + "." + svcName
	}
	for _, idx := range matches {
		methodName := body[idx[2]:idx[3]]
		inShape := body[idx[4]:idx[5]]
		outShape := body[idx[6]:idx[7]]
		delim := body[idx[8]:idx[9]]

		op := Operation{
			ID:          OperationID(qualSvc + "." + methodName),
			Protocol:    ProtocolRPC,
			Method:      "RPC",
			Path:        "/" + qualSvc + "/" + methodName,
			InputShape:  inShape,
			OutputShape: outShape,
		}
		if delim == "{" {
			if rpcBlock, ok := extractBraceBlock(body, idx[9]-1); ok {
				if hm := protoHTTPRe.FindStringSubmatch(rpcBlock); len(hm) == 3 {
					op.Protocol = ProtocolHTTP
					op.Method = strings.ToUpper(hm[1])
					op.Path = hm[2]
				}
			}
		}
		ops = append(ops, op)
	}
	return ops
}

func stripProtoComments(src string) string {
	var out strings.Builder
	out.Grow(len(src))
	i := 0
	for i < len(src) {
		if src[i] == '"' {
			out.WriteByte(src[i])
			i++
			for i < len(src) {
				out.WriteByte(src[i])
				if src[i] == '\\' && i+1 < len(src) {
					i++
					out.WriteByte(src[i])
				} else if src[i] == '"' {
					i++
					break
				}
				i++
			}
			continue
		}
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i += 2
			continue
		}
		out.WriteByte(src[i])
		i++
	}
	return out.String()
}

func extractBraceBlock(src string, openPos int) (string, bool) {
	if openPos < 0 || openPos >= len(src) || src[openPos] != '{' {
		return "", false
	}
	depth := 0
	for i := openPos; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[openPos+1 : i], true
			}
		}
	}
	return "", false
}

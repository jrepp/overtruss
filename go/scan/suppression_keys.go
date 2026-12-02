package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/scanner"
	"go/token"
	"net/url"
	"slices"
	"strings"
)

type suppressionDirective struct {
	line  int
	kind  suppressionKind
	rules []string
}

type suppressionKind string

const (
	suppressionNolint   suppressionKind = suppressionKind(countNolint)
	suppressionNosec    suppressionKind = suppressionKind(countNosec)
	suppressionKeyParts                 = 5
)

func suppressionFacts(file *ast.File, fset *token.FileSet, src []byte) []SuppressionFact {
	tokenFile := fset.File(file.Pos())
	if tokenFile == nil {
		return nil
	}
	var scannerState scanner.Scanner
	scannerState.Init(tokenFile, src, nil, scanner.ScanComments)
	var out []SuppressionFact
	for {
		pos, tok, text := scannerState.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		for _, directive := range parseSuppressionDirectives(text, tokenFile.PositionFor(pos, false).Line) {
			site, sitePos := suppressionSite(src, tokenFile, pos, token.Pos(int(pos)+len(text)))
			decl := declarationAnchor(file, sitePos)
			normalized := strings.Join(strings.Fields(site), " ")
			hash := sha256.Sum256([]byte(normalized))
			out = append(out, SuppressionFact{Line: directive.line, Kind: directive.kind,
				Rules: directive.rules, Anchor: decl, SiteHash: hex.EncodeToString(hash[:8])})
		}
	}
	return out
}

func suppressionInventoryKey(file string, fact SuppressionFact) string {
	return fmt.Sprintf("suppression-v3:%s:%s:%s#%s:%s", fact.Kind, strings.Join(fact.Rules, ","), url.QueryEscape(file), fact.Anchor, fact.SiteHash)
}

// SuppressionSourceFile decodes the source file from a versioned suppression
// inventory key. Other key details stay private to the scanner.
func SuppressionSourceFile(key string) (string, bool) {
	parts := strings.SplitN(key, ":", suppressionKeyParts)
	if len(parts) != suppressionKeyParts || parts[0] != "suppression-v3" || (parts[1] != string(suppressionNolint) && parts[1] != string(suppressionNosec)) || parts[2] == "" {
		return "", false
	}
	file, _, ok := strings.Cut(parts[3], "#")
	if !ok || file == "" || parts[4] == "" {
		return "", false
	}
	decoded, err := url.QueryUnescape(file)
	return decoded, err == nil && decoded != ""
}

func parseSuppressionDirectives(text string, start int) []suppressionDirective {
	if strings.HasPrefix(text, "//") && isNolintDirective(text) {
		body := strings.TrimLeft(strings.TrimPrefix(text, "//"), "/ ")
		body = strings.TrimPrefix(body, string(suppressionNolint))
		var rules []string
		if strings.HasPrefix(body, ":") {
			ruleText := strings.Fields(strings.TrimSpace(body[1:]))
			if len(ruleText) > 0 {
				rules = splitRules(ruleText[0])
			}
		}
		if len(rules) == 0 {
			rules = []string{"*"}
		}
		return []suppressionDirective{{line: start, kind: suppressionNolint, rules: rules}}
	}
	if strings.HasPrefix(text, "//gosec:disable") {
		after := strings.TrimPrefix(text, "//gosec:disable")
		if after == "" || after[0] == ' ' {
			rules := gosecRules(after)
			return []suppressionDirective{{line: start, kind: suppressionNosec, rules: rules}}
		}
	}
	body := text
	switch {
	case strings.HasPrefix(body, "//"):
		body = strings.TrimPrefix(body, "//")
	case strings.HasPrefix(body, "/*"):
		body = strings.TrimSuffix(strings.TrimPrefix(body, "/*"), "*/")
	default:
		return nil
	}
	var out []suppressionDirective
	for offset, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "* "))
		if strings.HasPrefix(line, "#nosec") {
			out = append(out, suppressionDirective{line: start + offset, kind: suppressionNosec, rules: gosecRules(strings.TrimPrefix(line, "#nosec"))})
		}
	}
	return out
}

func splitRules(text string) []string {
	var out []string
	for _, rule := range strings.Split(text, ",") {
		if rule = strings.TrimSpace(rule); rule != "" {
			out = append(out, rule)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func gosecRules(text string) []string {
	if before, _, ok := strings.Cut(text, "--"); ok {
		text = before
	}
	var rules []string
	for _, field := range strings.Fields(strings.ReplaceAll(text, ",", " ")) {
		if len(field) < 2 || field[0] != 'G' {
			continue
		}
		digits := true
		for _, r := range field[1:] {
			if r < '0' || r > '9' {
				digits = false
				break
			}
		}
		if digits {
			rules = append(rules, field)
		}
	}
	if len(rules) == 0 {
		return []string{"*"}
	}
	slices.Sort(rules)
	return slices.Compact(rules)
}

func suppressionSite(src []byte, file *token.File, commentStart, commentEnd token.Pos) (string, token.Pos) {
	start := file.Offset(commentStart)
	end := file.Offset(commentEnd)
	lineStart := start
	for lineStart > 0 && src[lineStart-1] != '\n' {
		lineStart--
	}
	if prefix := strings.TrimSpace(string(src[lineStart:start])); prefix != "" {
		return prefix, firstSourcePos(src, file, lineStart, start)
	}
	lineEnd := end
	for lineEnd < len(src) && src[lineEnd] != '\n' {
		lineEnd++
	}
	if suffix := strings.TrimSpace(string(src[end:lineEnd])); suffix != "" {
		return suffix, firstSourcePos(src, file, end, lineEnd)
	}
	for offset := lineEnd + 1; offset <= len(src); {
		nextEnd := offset
		for nextEnd < len(src) && src[nextEnd] != '\n' {
			nextEnd++
		}
		line := strings.TrimSpace(string(src[offset:nextEnd]))
		if line != "" && !strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "/*") && !strings.HasPrefix(line, "*") {
			return line, firstSourcePos(src, file, offset, nextEnd)
		}
		if nextEnd == len(src) {
			break
		}
		offset = nextEnd + 1
	}
	return "", commentStart
}

func firstSourcePos(src []byte, file *token.File, start, end int) token.Pos {
	for start < end && (src[start] == ' ' || src[start] == '\t' || src[start] == '\r') {
		start++
	}
	return file.Pos(start)
}

func declarationAnchor(file *ast.File, pos token.Pos) string {
	for _, decl := range file.Decls {
		if pos < decl.Pos() || pos > decl.End() {
			continue
		}
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				return "func:" + d.Name.Name
			}
			return "method:" + receiverName(d.Recv.List[0].Type) + "." + d.Name.Name
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if pos < spec.Pos() || pos > spec.End() {
					continue
				}
				switch s := spec.(type) {
				case *ast.TypeSpec:
					return "type:" + s.Name.Name
				case *ast.ValueSpec:
					names := make([]string, 0, len(s.Names))
					for _, name := range s.Names {
						names = append(names, name.Name)
					}
					return d.Tok.String() + ":" + strings.Join(names, ",")
				}
			}
			return "decl:" + d.Tok.String()
		}
	}
	return "file"
}

func receiverName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return receiverName(e.X)
	case *ast.IndexExpr:
		return receiverName(e.X)
	case *ast.IndexListExpr:
		return receiverName(e.X)
	case *ast.SelectorExpr:
		return receiverName(e.X) + "." + e.Sel.Name
	default:
		return "receiver"
	}
}

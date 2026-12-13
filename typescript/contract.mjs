import { readFileSync, readdirSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import ts from 'typescript';

export const validatedResponseParseCode = 'typescript.contract.validated-response-parse';

const skipDirs = new Set(['.git', 'node_modules', 'dist', 'build', 'coverage', '.next', 'storybook']);
const sourceFile = /\.(?:[cm]?[jt]s|[jt]sx)$/i;
const nonProdFile = /(?:\.test|\.spec|\.stories)\.(?:[cm]?[jt]s|[jt]sx)$/i;
const fetchTransports = new Set(['fetch', 'apiFetch', 'apiFetchJson', 'apiFetchJSON']);
const axiosMethods = new Set(['get', 'post', 'put', 'patch', 'delete', 'head', 'options']);

function* walkFiles(root, dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      if (!skipDirs.has(entry.name)) yield* walkFiles(root, full);
      continue;
    }
    if (!entry.isFile() || !sourceFile.test(entry.name) || nonProdFile.test(entry.name)) continue;
    yield relative(root, full).split(sep).join('/');
  }
}

function resolveTransport(expr) {
  if (ts.isIdentifier(expr) && fetchTransports.has(expr.text)) {
    return { transport: expr.text, defaultMethod: 'GET' };
  }
  if (ts.isPropertyAccessExpression(expr)) {
    const prop = expr.name.text;
    if (prop === 'fetch' && ts.isIdentifier(expr.expression) && (expr.expression.text === 'window' || expr.expression.text === 'globalThis')) {
      return { transport: 'fetch', defaultMethod: 'GET' };
    }
    if (ts.isIdentifier(expr.expression) && expr.expression.text === 'axios' && axiosMethods.has(prop)) {
      return { transport: `axios.${prop}`, defaultMethod: prop.toUpperCase() };
    }
  }
  return null;
}

function extractPath(expr, constBindings, depth = 0) {
  if (!expr || depth > 4) return { path: '', dynamic: true };
  if (ts.isParenthesizedExpression(expr)) return extractPath(expr.expression, constBindings, depth + 1);
  if (ts.isStringLiteral(expr) || ts.isNoSubstitutionTemplateLiteral(expr)) {
    return { path: stripOrigin(expr.text), dynamic: false };
  }
  if (ts.isTemplateExpression(expr)) {
    let raw = expr.head.text;
    for (let i = 0; i < expr.templateSpans.length; i++) {
      const span = expr.templateSpans[i];
      if (i === 0 && raw === '' && span.literal.text.startsWith('/')) {
        raw += span.literal.text;
      } else {
        raw += '{param}' + span.literal.text;
      }
    }
    return { path: stripOrigin(raw), dynamic: false };
  }
  if (ts.isIdentifier(expr) && constBindings.has(expr.text)) {
    return extractPath(constBindings.get(expr.text), constBindings, depth + 1);
  }
  if (ts.isCallExpression(expr) && expr.arguments.length >= 1) {
    for (const arg of expr.arguments) {
      const candidate = extractPath(arg, constBindings, depth + 1);
      if (!candidate.dynamic && candidate.path.startsWith('/')) return candidate;
    }
  }
  return { path: '', dynamic: true };
}

function stripOrigin(raw) {
  const trimmed = raw.trim();
  if (/^https?:\/\//i.test(trimmed)) {
    const slash = trimmed.indexOf('/', trimmed.indexOf('://') + 3);
    return slash >= 0 ? trimmed.slice(slash) : '/';
  }
  return trimmed;
}

function extractMethod(initExpr, fallback) {
  if (!initExpr || !ts.isObjectLiteralExpression(initExpr)) return fallback;
  for (const prop of initExpr.properties) {
    if (!ts.isPropertyAssignment(prop)) continue;
    const key = ts.isIdentifier(prop.name) || ts.isStringLiteral(prop.name) ? prop.name.text : '';
    if (key !== 'method') continue;
    if (ts.isStringLiteral(prop.initializer) || ts.isNoSubstitutionTemplateLiteral(prop.initializer)) {
      return prop.initializer.text.trim().toUpperCase();
    }
    return 'UNKNOWN';
  }
  return fallback;
}

function unwrapJsonCall(expr) {
  let cur = expr;
  while (cur) {
    if (ts.isParenthesizedExpression(cur)) {
      cur = cur.expression;
    } else if (ts.isAwaitExpression(cur)) {
      cur = cur.expression;
    } else {
      break;
    }
  }
  if (!cur || !ts.isCallExpression(cur)) return false;
  return ts.isPropertyAccessExpression(cur.expression) && cur.expression.name.text === 'json';
}

function isTrivialTypeAssertion(typeNode) {
  if (!typeNode) return true;
  return typeNode.kind === ts.SyntaxKind.UnknownKeyword || typeNode.kind === ts.SyntaxKind.AnyKeyword;
}

export function extractContractObservations(root, serviceName = '') {
  const observations = [];
  for (const file of walkFiles(root, root)) {
    const unit = ts.createSourceFile(file, readFileSync(join(root, file), 'utf8'), ts.ScriptTarget.Latest, true);
    const language = /\.[cm]?js|jsx$/i.test(file) ? 'javascript' : 'typescript';
    const constBindings = new Map();
    const visit = (node) => {
      if (ts.isVariableDeclaration(node) && ts.isIdentifier(node.name) && node.initializer) {
        constBindings.set(node.name.text, node.initializer);
      }
      if (ts.isCallExpression(node)) {
        const info = resolveTransport(node.expression);
        if (info && node.arguments.length >= 1) {
          const { path, dynamic } = extractPath(node.arguments[0], constBindings);
          const method = extractMethod(node.arguments[1], info.defaultMethod);
          const { line } = unit.getLineAndCharacterOfPosition(node.getStart(unit));
          const obs = {
            language,
            file,
            line: line + 1,
            transport: info.transport,
            method,
            path,
          };
          if (serviceName) obs.service = serviceName;
          if (dynamic) obs.dynamic = true;
          observations.push(obs);
        }
      }
      ts.forEachChild(node, visit);
    };
    visit(unit);
  }
  return { schema: 'overtruss/api-contract/v1', observations };
}

export function checkValidatedResponseParse(root) {
  const sites = [];
  let files = 0;
  for (const file of walkFiles(root, root)) {
    files++;
    const unit = ts.createSourceFile(file, readFileSync(join(root, file), 'utf8'), ts.ScriptTarget.Latest, true);
    const visit = (node) => {
      if ((ts.isAsExpression(node) || ts.isTypeAssertionExpression(node)) &&
          !isTrivialTypeAssertion(node.type) &&
          unwrapJsonCall(node.expression)) {
        const { line } = unit.getLineAndCharacterOfPosition(node.getStart(unit));
        sites.push({
          label: `${file}:${line + 1}`,
          count: 1,
          files: [file],
          message: 'response .json() is cast with a type assertion without runtime schema validation; parse with a boundary validator (e.g. schema.parse(await res.json()))',
        });
      }
      ts.forEachChild(node, visit);
    };
    visit(unit);
  }
  return { files, sites };
}

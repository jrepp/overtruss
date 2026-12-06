#!/usr/bin/env node
import { readFileSync, readdirSync } from 'node:fs';
import { join, matchesGlob, relative, resolve, sep } from 'node:path';
import ts from 'typescript';

const code = 'typescript.architecture.restricted-named-imports';
const skip = new Set(['.git', 'node_modules', 'dist', 'build', 'coverage', '.next']);
const source = /\.(?:[cm]?[jt]s|[jt]sx)$/i;

function readPolicy(file) {
  const policy = JSON.parse(readFileSync(file, 'utf8'));
  const strings = value => Array.isArray(value) && value.every(s => typeof s === 'string' && s.length);
  if (!policy || !strings(policy.files) || !policy.files.length || !strings(policy.except ?? []) ||
      !['module', 'name', 'reason'].every(k => typeof policy[k] === 'string' && policy[k].trim()) ||
      Object.keys(policy).some(k => !['files', 'except', 'module', 'name', 'reason'].includes(k))) {
    throw new Error('Expected a policy with files, module, name, reason and optional except patterns');
  }
  return policy;
}

function* sources(root, dir, policy) {
  for (const entry of readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name < b.name ? -1 : a.name > b.name ? 1 : 0)) {
    const path = join(dir, entry.name);
    if (entry.isDirectory() && !skip.has(entry.name)) yield* sources(root, path, policy);
    if (!entry.isFile() || !source.test(entry.name)) continue;
    const name = relative(root, path).split(sep).join('/');
    if (policy.files.some(p => matchesGlob(name, p)) && !(policy.except ?? []).some(p => matchesGlob(name, p))) {
      yield name;
    }
  }
}

function restricted(node, name) {
  if (ts.isImportDeclaration(node)) {
    const clause = node.importClause;
    if (name === 'default' && clause?.name) return true;
    const bindings = clause?.namedBindings;
    return bindings && (ts.isNamespaceImport(bindings) ||
      bindings.elements.some(e => (e.propertyName ?? e.name).text === name));
  }
  if (ts.isExportDeclaration(node)) {
    const bindings = node.exportClause;
    if (!bindings) return name !== 'default';
    return ts.isNamespaceExport(bindings) ||
      bindings.elements.some(e => (e.propertyName ?? e.name).text === name);
  }
  return false;
}

function check(root, policy) {
  let files = 0, findings = 0, incomplete = false;
  for (const file of sources(root, root, policy)) {
    files++;
    const unit = ts.createSourceFile(file, readFileSync(join(root, file), 'utf8'), ts.ScriptTarget.Latest, true);
    for (const diagnostic of unit.parseDiagnostics) {
      const { line } = unit.getLineAndCharacterOfPosition(diagnostic.start ?? 0);
      console.error(`${file}:${line + 1} ${ts.flattenDiagnosticMessageText(diagnostic.messageText, '\n')}`);
      incomplete = true;
    }
    for (const node of unit.statements) {
      if (node.moduleSpecifier?.text !== policy.module || !restricted(node, policy.name)) continue;
      const { line } = unit.getLineAndCharacterOfPosition(node.getStart(unit));
      console.log(`${file}:${line + 1} ${code} ${policy.module}#${policy.name} — ${policy.reason}`);
      findings++;
    }
  }
  if (!files) throw new Error('No JavaScript or TypeScript files matched the policy');
  console.log(`${code}: ${findings} restricted declarations in ${files} files checked`);
  return incomplete ? 2 : findings ? 1 : 0;
}

const [command, rule, directory, config, ...extra] = process.argv.slice(2);
try {
  if (command === 'list' && rule === undefined) console.log(code);
  else if (command === 'check' && rule === code && directory && config && !extra.length) {
    process.exitCode = check(resolve(directory), readPolicy(config));
  } else throw new Error(`Usage: overtruss-typescript list | check ${code} SOURCE_DIRECTORY POLICY.json`);
} catch (error) {
  console.error(error.message);
  process.exitCode = 2;
}

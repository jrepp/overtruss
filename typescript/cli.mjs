#!/usr/bin/env node
import { readFileSync, readdirSync } from 'node:fs';
import { join, matchesGlob, relative, resolve, sep } from 'node:path';
import ts from 'typescript';
import { auditESLint } from './eslint.mjs';
import { checkValidatedResponseParse, extractContractObservations, validatedResponseParseCode } from './contract.mjs';

const code = 'typescript.architecture.restricted-named-imports';
const skip = new Set(['.git', 'node_modules', 'dist', 'build', 'coverage', '.next']);
const source = /\.(?:[cm]?[jt]s|[jt]sx)$/i;

function nativePolicy(policy) {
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

function scan(root, policy) {
  const sites = [], errors = [];
  let files = 0;
  for (const file of sources(root, root, policy)) {
    files++;
    const unit = ts.createSourceFile(file, readFileSync(join(root, file), 'utf8'), ts.ScriptTarget.Latest, true);
    for (const diagnostic of unit.parseDiagnostics) {
      const { line } = unit.getLineAndCharacterOfPosition(diagnostic.start ?? 0);
      errors.push(`${file}:${line + 1} ${ts.flattenDiagnosticMessageText(diagnostic.messageText, '\n')}`);
    }
    for (const node of unit.statements) {
      if (node.moduleSpecifier?.text !== policy.module || !restricted(node, policy.name)) continue;
      const { line } = unit.getLineAndCharacterOfPosition(node.getStart(unit));
      sites.push({ label: `${file}:${line + 1}`, count: 1, files: [file] });
    }
  }
  if (!files) errors.push('No JavaScript or TypeScript files matched the policy');
  return { files, sites, errors, rule: `${policy.module}#${policy.name} — ${policy.reason}` };
}

async function run(directory, config, audit) {
  let result;
  try {
    const policy = JSON.parse(readFileSync(config, 'utf8'));
    if (audit && policy && Object.hasOwn(policy, 'eslint')) return auditESLint(resolve(directory), policy);
    result = scan(resolve(directory), nativePolicy(policy));
  } catch (error) {
    result = { files: 0, sites: [], errors: [error.message], rule: '' };
  }
  const { files, sites, errors, rule } = result;
  if (audit) {
    const status = errors.length ? 'not_run' : sites.length ? 'violation' : 'pass';
    console.log(JSON.stringify({ schema: 'truss-result/v1', kind: 'audit', point: 'nightly',
      producer: { tool: 'overtruss-typescript' }, scope: { whole: true },
      outcomes: [{ truss_code: code, status, existing_count: sites.length, sites,
        detail: [`${files} files checked`, rule, ...errors].filter(Boolean).join('\n') }] }));
    return errors.length ? 1 : 0;
  }
  for (const site of sites) console.log(`${site.label} ${code} ${rule}`);
  for (const error of errors) console.error(error);
  console.log(`${code}: ${sites.length} restricted declarations in ${files} files checked`);
  return errors.length ? 2 : sites.length ? 1 : 0;
}

const [command, rule, directory, config, ...extra] = process.argv.slice(2);
try {
  if (command === 'list' && rule === undefined) {
    console.log(code);
    console.log(validatedResponseParseCode);
  } else if (command === 'check' && rule === code && directory && config && !extra.length) {
    process.exitCode = await run(directory, config, false);
  } else if (command === 'check' && rule === validatedResponseParseCode && directory && !config && !extra.length) {
    const { files, sites } = checkValidatedResponseParse(resolve(directory));
    for (const site of sites) console.log(`${site.label} ${validatedResponseParseCode} ${site.message}`);
    console.log(`${validatedResponseParseCode}: ${sites.length} unvalidated response casts in ${files} files checked`);
    process.exitCode = sites.length ? 1 : 0;
  } else if (command === 'audit' && rule === '--json' && directory && config && !extra.length) {
    process.exitCode = await run(directory, config, true);
  } else if (command === 'contract-extract' && rule) {
    const rest = [directory, config, ...extra].filter(Boolean);
    let serviceName = '';
    if (rest.length === 2 && rest[0] === '--service') serviceName = rest[1];
    else if (rest.length) throw new Error('Usage: overtruss-typescript contract-extract SOURCE_DIRECTORY [--service NAME]');
    console.log(JSON.stringify(extractContractObservations(resolve(rule), serviceName), null, 2));
  } else throw new Error(`Usage: overtruss-typescript list | check ${code} SOURCE_DIRECTORY POLICY.json | check ${validatedResponseParseCode} SOURCE_DIRECTORY | audit --json SOURCE_DIRECTORY POLICY.json | contract-extract SOURCE_DIRECTORY [--service NAME]`);
} catch (error) {
  console.error(error.message);
  process.exitCode = 2;
}

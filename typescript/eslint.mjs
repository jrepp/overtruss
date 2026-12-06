import { createRequire } from 'node:module';
import { join, relative, sep } from 'node:path';

function claims(policy) {
  const code = /^(?:javascript|typescript)\.[a-z][a-z0-9]*(?:-[a-z0-9]+)*\.[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/;
  if (!Array.isArray(policy.files) || !policy.files.length || !policy.files.every(f => typeof f === 'string' && f.trim()) ||
      !policy.eslint || typeof policy.eslint !== 'object' || Array.isArray(policy.eslint) ||
      Object.keys(policy).some(k => !['files', 'eslint'].includes(k))) {
    throw new Error('Expected files and an eslint rule-to-truss mapping');
  }
  const entries = Object.entries(policy.eslint).sort(([a], [b]) => a.localeCompare(b, 'en'));
  if (!entries.length || entries.some(([id, value]) => !id.trim() || typeof value !== 'string' || !code.test(value)) ||
      new Set(entries.map(([, value]) => value)).size !== entries.length) {
    throw new Error('Map each ESLint rule to a distinct javascript or typescript truss code');
  }
  return entries.map(([id, truss_code]) => ({ id, truss_code, enabled: 0, configured: false, sites: [], notes: [], errors: [] }));
}

function collect(rule, result, path, config) {
  const setting = config.rules?.[rule.id];
  const messages = result.messages.filter(m => m.ruleId === rule.id);
  const suppressed = result.suppressedMessages.filter(m => m.ruleId === rule.id);
  if (setting !== undefined) rule.configured = true;
  if (!(setting?.[0] > 0 || messages.length || suppressed.length)) return;
  rule.enabled++;
  const label = m => `${path}:${m.line ?? 1}:${m.column ?? 1} ${m.severity === 2 ? 'error' : 'warning'} ${m.message}`;
  for (const diagnostic of result.messages.filter(m => m.fatal || (!m.ruleId && m.severity === 2))) {
    rule.errors.push(label(diagnostic));
  }
  for (const diagnostic of messages) rule.sites.push({ label: label(diagnostic), files: [path], count: 1 });
  for (const diagnostic of suppressed) rule.notes.push(`Suppressed ${label(diagnostic)}`);
}

export async function auditESLint(root, policy) {
  const rules = claims(policy);
  const report = { schema: 'truss-result/v1', kind: 'audit', point: 'nightly',
    producer: { tool: 'eslint' }, scope: { files: policy.files }, outcomes: [], excluded: [] };
  try {
    // Project configs and plugins can resolve paths against the process directory.
    process.chdir(root);
    const { ESLint } = createRequire(join(root, 'package.json'))('eslint');
    report.producer.version = ESLint.version;
    if (ESLint.version.split('.')[0] !== '10') throw new Error('This worker requires project-installed ESLint 10');
    const lint = new ESLint({ cwd: root, cache: false, fix: false });
    const results = await lint.lintFiles(policy.files);
    for (const result of results.sort((a, b) => a.filePath.localeCompare(b.filePath, 'en'))) {
      const path = relative(root, result.filePath).split(sep).join('/');
      const config = await lint.calculateConfigForFile(result.filePath);
      if (!config) {
        (report.scope.skipped ??= []).push(path);
        continue;
      }
      for (const rule of rules) collect(rule, result, path, config);
    }
  } catch (error) {
    for (const rule of rules) rule.errors.push(error.message);
  }
  for (const rule of rules) {
    const { id, truss_code, sites, enabled, errors, notes } = rule;
    if (!enabled && !errors.length) {
      if (rule.configured) {
        report.excluded.push({ truss_code, reason: `${id} disabled across selected files` });
        continue;
      }
      errors.push(`No selected file configured ${id}`);
    }
    report.outcomes.push({ truss_code, status: errors.length ? 'not_run' : sites.length ? 'violation' : 'pass',
      existing_count: sites.length, sites, detail: [`${id} enabled in ${enabled} files`, ...notes, ...errors].join('\n') });
  }
  console.log(JSON.stringify(report));
  return !report.outcomes.length || report.outcomes.some(o => o.status === 'not_run') ? 1 : 0;
}

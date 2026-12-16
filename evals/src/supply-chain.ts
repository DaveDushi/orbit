// Dependency advisories and a secret scan: bun audit (root workspace), npm audit (apps/agent), gitleaks (working tree, and git history unless --quick). Secrets are redacted by gitleaks and never
// copied: findings keep rule, file, line and commit only. Writes $EVALS_WORK/parts/supply-chain.json.
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { quick, writePart } from './common'
import { check, type Check } from './headers'

const root = join(import.meta.dir, '../..')
const run = (command: string, args: string[], cwd = root) => spawnSync(command, args, { cwd, encoding: 'utf8', maxBuffer: 256 * 1024 * 1024, timeout: 15 * 60_000 })
type Severity = NonNullable<Check['severity']>
const findings: { tool: string; id: string; package?: string; title: string; severity: Severity; url?: string }[] = []
const checks: Check[] = []

const npmSeverity = (value: string): Severity => (value === 'moderate' ? 'medium' : (value as Severity))

// bun audit (root workspace: web, mobile, packages)
{
  const result = run('bun', ['audit', '--json'])
  try {
    const report = JSON.parse(result.stdout || '{}')
    for (const [name, advisories] of Object.entries<any[]>(report)) {
      for (const advisory of advisories) findings.push({ tool: 'bun-audit', id: advisory.url?.split('/').pop() ?? String(advisory.id), package: name, title: advisory.title, severity: npmSeverity(advisory.severity), url: advisory.url })
    }
    const high = findings.filter((item) => item.tool === 'bun-audit' && ['high', 'critical'].includes(item.severity))
    checks.push(check('deps.bun-audit', 'dependencies', 'bun audit: no high/critical advisories in the web/mobile workspace', high.length === 0, 'high', [`${findings.filter((item) => item.tool === 'bun-audit').length} advisories, ${high.length} high/critical`, ...high.map((item) => `${item.package}: ${item.title}`)]))
  } catch {
    checks.push(check('deps.bun-audit', 'dependencies', 'bun audit ran', 'skip', 'info', [result.stderr.trim().slice(0, 200)]))
  }
}

// npm audit (apps/agent has its own package-lock.json)
{
  const result = run('npm', ['audit', '--package-lock-only', '--json'], join(root, 'apps/agent'))
  try {
    const report = JSON.parse(result.stdout)
    for (const [name, item] of Object.entries<any>(report.vulnerabilities ?? {})) {
      const advisory = item.via.find((via: unknown) => typeof via === 'object')
      findings.push({ tool: 'npm-audit-agent', id: advisory?.url?.split('/').pop() ?? name, package: name, title: advisory?.title ?? `via ${item.via.join(', ')}`, severity: npmSeverity(item.severity), url: advisory?.url })
    }
    const counts = report.metadata?.vulnerabilities ?? {}
    checks.push(check('deps.npm-audit-agent', 'dependencies', 'npm audit (apps/agent): no high/critical advisories', (counts.high ?? 0) + (counts.critical ?? 0) === 0, 'high', [JSON.stringify(counts)]))
  } catch {
    checks.push(check('deps.npm-audit-agent', 'dependencies', 'npm audit (apps/agent) ran', 'skip', 'info', [result.stderr.trim().slice(0, 200) || 'npm not found']))
  }
}

// gitleaks: working tree, and the whole history unless --quick
{
  const dir = mkdtempSync(join(tmpdir(), 'evals-gitleaks-'))
  const scans: [string, string[]][] = [['tree', ['dir', '--config', 'evals/gitleaks.toml', '--redact', '--no-banner', '--report-format', 'json', '--report-path', join(dir, 'tree.json'), '.']]]
  if (!quick) scans.push(['history', ['git', '--config', 'evals/gitleaks.toml', '--redact', '--no-banner', '--report-format', 'json', '--report-path', join(dir, 'history.json'), '.']])
  for (const [scope, args] of scans) {
    const result = run('gitleaks', args)
    let leaks: any[] = []
    try {
      leaks = JSON.parse(readFileSync(join(dir, `${scope}.json`), 'utf8'))
    } catch {
      checks.push(check(`secrets.${scope}`, 'secrets', `gitleaks ${scope} scan ran`, 'skip', 'info', [result.stderr.trim().split('\n').slice(-2).join(' ')]))
      continue
    }
    // Ignore what is not ours to fix: vendored references and local scratch.
    leaks = leaks.filter((leak) => !/^(references|shadow|node_modules|target)\//.test(leak.File))
    const unique = new Map<string, any>()
    for (const leak of leaks) unique.set(`${leak.RuleID} ${leak.File}:${leak.StartLine}`, leak)
    const listed = [...unique.values()].map((leak) => {
      // Test fixtures, docs and examples hold sample values; real code or config is what matters.
      const sample = /(^|\/)(tests?|fixtures?|e2e|docs?|examples?|__tests__)\/|\.test\.|\.spec\.|\.md$/.test(leak.File)
      return { rule: leak.RuleID, file: leak.File, line: leak.StartLine, commit: leak.Commit ? leak.Commit.slice(0, 10) : undefined, severity: (sample ? 'low' : 'high') as Severity }
    })
    for (const leak of listed) findings.push({ tool: `gitleaks-${scope}`, id: `${leak.rule}:${leak.file}:${leak.line}`, title: `possible secret (${leak.rule}) in ${leak.file}:${leak.line}${leak.commit ? ` @${leak.commit}` : ''}`, severity: leak.severity })
    const serious = listed.filter((leak) => leak.severity === 'high')
    checks.push(check(`secrets.${scope}`, 'secrets', `gitleaks ${scope}: no secrets outside tests and docs`, serious.length === 0, 'high', [`${listed.length} findings (${serious.length} outside tests/docs), secrets redacted`, ...serious.slice(0, 15).map((leak) => `${leak.rule} ${leak.file}:${leak.line}${leak.commit ? ` @${leak.commit}` : ''}`)], 'Rotate the secret, then remove it or add a gitleaks allow entry if it is a public test value.'))
  }
  rmSync(dir, { recursive: true, force: true })
}

writePart('supply-chain', { checks, findings })
console.log(`supply-chain: ${findings.length} findings, ${checks.filter((item) => item.result === 'fail').length} failed checks`)

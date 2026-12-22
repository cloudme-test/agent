// Published texts must not carry the private repository's internal references: plan and ruling numbers ("plan
// P11c", "rulings R116", "R48", "(R1)", "计划 P11"), design-document sections and notes ("design 5.3", "design note
// D1", "设计 5.3") and private paths (server/internal/..., scripts/release/..., deploy/..., docs/ops/...). They mean
// nothing to readers and point at documents nobody outside can open.
//   node scripts/check-internal-refs.mjs             the docs site: api/openapi.yaml (the copy of
//                                                    server/api/openapi.yaml, whose descriptions come from the
//                                                    server's OpenAPI annotations) and every published Markdown page,
//                                                    the generated API references and zh-tw pages included
//   node agent/docs/scripts/check-internal-refs.mjs <path>...   these files or directories (web-ci: the site's
//                                                    texts in ui/locales and web/src/content)
// Part of `pnpm run check` here and of web-ci; exits 1 and lists file:line on a hit. Fix the source text (for the API
// reference: the doc tags in server/, then regenerate), never the generated file.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')

export const INTERNAL_REFS = [
  [/\bplans? P\d/i, 'plan number'],
  [/计划\s*P\d/, 'plan number'],
  [/\bP\d{1,2}[a-e]\b/, 'plan number'],
  [/\bP\d{1,2}['’]s\b/, 'plan number'],
  [/\(P\d{1,2}[a-e]?\)/, 'plan number'],
  [/\brulings? R\d/i, 'ruling number'],
  [/裁决\s*R\d/, 'ruling number'],
  [/\bR\d{2,3}\b/, 'ruling number'],
  [/[(/]R\d{1,3}\b|\bR\d{1,3}[)/]/, 'ruling number'],
  [/\bdesign(?: doc(?:ument)?)?(?: notes?)?\s+(?:§\s*)?\d/i, 'design-document section'],
  [/\bdesign notes?\s+[A-Z]\d/i, 'design note'],
  [/\bdesign\s*§/i, 'design-document section'],
  [/\bcontract\s*§/i, 'contract section'],
  [/设计(?:文档)?\s*\d/, 'design-document section'],
  [/\bserver\/(?:internal|cmd|migrations)\b/, 'private path'],
  [/(?:^|[^\w./-])(?:scripts\/(?:ci|release|deploy|ui)|deploy)\//, 'private path'],
  [/\.superpowers\b/, 'private path'],
  [/\/Users\//, 'private path'],
  [/\bdocs\/ops\b/, 'private path'],
]

// findInternalRefs returns "line: label: text" for every line of text that matches a pattern.
export function findInternalRefs(text) {
  const hits = []
  text.split('\n').forEach((line, i) => {
    for (const [re, label] of INTERNAL_REFS) {
      const m = line.match(re)
      if (m) {
        hits.push(`${i + 1}: ${label} "${m[0]}"`)
        break
      }
    }
  })
  return hits
}

// files yields the files of dir with one of exts, depth first; skip names directories and files left out (relative
// to dir: the docs' srcExclude, README.md and scripts/**).
function* files(dir, exts, skip = new Set(), top = dir) {
  for (const name of readdirSync(dir).sort()) {
    if (name === 'node_modules' || name.startsWith('.')) continue
    const p = join(dir, name)
    if (skip.has(relative(top, p))) continue
    if (statSync(p).isDirectory()) yield* files(p, exts, skip, top)
    else if (exts.some((e) => name.endsWith(e)) && !name.includes('.test.')) yield p
  }
}

// selfTest guards the patterns themselves: each must still catch what it is for and leave ordinary text alone.
function selfTest() {
  const hit = ['plan P11c task 2', 'Plans P9a', '(rulings R48)', 'ruling R91', 'see R116', 'R62/R90', '(P10a, settings key)',
    "P3's gateway", '(P11)', 'see (R1)', 'R1/R2', '计划 P11', '裁决 R1', '设计 5.3', '见设计文档 2.1',
    'design 5.3', '(design 3.9)', 'Design document 2.1', 'design note D1', 'design §2.8', 'sign-on contract §4.2', 'design notes E4',
    'server/internal/results', 'server/cmd/cmt-release', 'server/migrations/pg', 'scripts/release/sign.sh', '(deploy/images.lock)',
    '.superpowers/reviews', 'at /Users/someone/x', 'docs/ops/release.md']
  const miss = ['Cloudflare R2', 'R2 storage', 'HTTP/2', 'P95 latency', 'P95s', 'R1', 'the design of the API', 'designs 3 nodes',
    'IPv6 /64', 'docs/api/reference', 'scripts/zhtw.ts', 'agent/docs/scripts/gen-api.mjs', 'deploy the agent', 'internal error',
    'v1.2.3', 'SHA-256', 'a P2P network', '设计精良', 'P2 and P3 priorities']
  const bad = [...hit.filter((t) => findInternalRefs(t).length === 0).map((t) => `not caught: ${t}`),
    ...miss.filter((t) => findInternalRefs(t).length !== 0).map((t) => `caught by mistake: ${t}`)]
  if (bad.length) {
    console.error(`check-internal-refs: the patterns are broken:\n  ${bad.join('\n  ')}`)
    process.exit(2)
  }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  selfTest()
  const args = process.argv.slice(2)
  const base = args.length ? process.cwd() : root
  const list = args.length
    ? args.flatMap((a) => (statSync(a).isDirectory() ? [...files(a, ['.json', '.ts', '.mts', '.vue', '.md', '.yaml'])] : [a]))
    : [join(root, 'api', 'openapi.yaml'), ...files(root, ['.md'], new Set(['README.md', 'scripts']))]
  const problems = []
  for (const f of list) {
    for (const h of findInternalRefs(readFileSync(f, 'utf8'))) problems.push(`${relative(base, f)}:${h}`)
  }
  if (problems.length) {
    console.error('internal references in published texts (fix the source, then regenerate):')
    for (const p of problems) console.error(`  ${p}`)
    process.exit(1)
  }
  console.log(`internal references: none in ${list.length} files`)
}

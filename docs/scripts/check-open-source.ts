// Checks of the open-source switch (.vitepress/open-source.mts).
//   node scripts/check-open-source.ts                  the sources: every page's <!-- open-source --> blocks are
//                                                      balanced, and security.txt points at this site's policy page
//   node scripts/check-open-source.ts --dist <dir>...  a build output (the docs' .vitepress/dist, the site's web/dist):
//                                                      while the switch is off, no file may contain the GitHub
//                                                      repository or the GHCR image address
// Exit 1 on a problem. Part of `pnpm run check` (sources) and `pnpm run check:dist` here, and of the private repository's CI for web/dist.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { PUBLIC_REPO_RE, selectOpenSource } from '../.vitepress/open-source-blocks.mts'
import { OPEN_SOURCE } from '../.vitepress/open-source.mts'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const problems: string[] = []

function* files(dir: string, skip: Set<string>): Generator<string> {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) {
      if (!skip.has(name)) yield* files(p, skip)
    } else {
      yield p
    }
  }
}

const args = process.argv.slice(2)
if (args[0] === '--dist') {
  const dirs = args.slice(1)
  if (dirs.length === 0) {
    console.error('usage: check-open-source.ts [--dist <dir>...]')
    process.exit(2)
  }
  if (OPEN_SOURCE) {
    console.log('open-source: the switch is on (the agent is open source), the build output may link GitHub and GHCR')
    process.exit(0)
  }
  for (const dir of dirs) {
    if (!existsSync(join(dir, 'index.html'))) {
      problems.push(`${dir}: no index.html, build first`)
      continue
    }
    const before = problems.length
    let n = 0
    for (const f of files(dir, new Set())) {
      n++
      // latin1 reads any byte, so binary files are scanned too (the addresses are ASCII).
      const m = PUBLIC_REPO_RE.exec(readFileSync(f, 'latin1'))
      if (m) problems.push(`${relative(process.cwd(), f)}: contains ${m[0]}`)
    }
    if (problems.length === before) console.log(`open-source: ${dir}: ${n} files, no GitHub or GHCR address`)
  }
} else if (args.length === 0) {
  for (const f of files(root, new Set(['node_modules', '.vitepress', 'scripts', 'public']))) {
    if (!f.endsWith('.md')) continue
    const src = readFileSync(f, 'utf8')
    for (const on of [false, true]) {
      try {
        selectOpenSource(src, on, relative(root, f))
      } catch (e) {
        problems.push((e as Error).message)
        break
      }
    }
  }
  // The file is published as it is while the switch is off (config.mts rewrites its Policy line once it is on). The
  // policy page is the English one at the root of the docs (the default language, no prefix).
  const txt = readFileSync(join(root, 'public/.well-known/security.txt'), 'utf8')
  const policy = txt.split('\n').filter((l) => l.startsWith('Policy:'))
  if (policy.length !== 1 || policy[0] !== 'Policy: https://www.cloud.me/docs/security') {
    problems.push(`security.txt: wants exactly one line "Policy: https://www.cloud.me/docs/security", has ${JSON.stringify(policy)}`)
  }
  if (PUBLIC_REPO_RE.test(txt)) problems.push('security.txt: contains the GitHub or GHCR address')
  if (!existsSync(join(root, 'security.md'))) problems.push('security.txt: its Policy page security.md is missing')
  if (problems.length === 0) console.log('open-source: page blocks balanced, security.txt points at /docs/security')
} else {
  console.error('usage: check-open-source.ts [--dist <dir>...]')
  process.exit(2)
}
if (problems.length) {
  for (const p of problems) console.error(`open-source: ${p}`)
  process.exit(1)
}

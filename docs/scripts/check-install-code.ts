// The code of nodes/install.md is the same in every language: the packaging test of the Podman install runs the
// English page's Quadlet units, so a language whose commands or files differed would show what nobody tested.
// Each page's fenced code blocks, in order and with their info strings, must equal the English page's; the token
// placeholder of the Chinese pages (你的令牌, 你的權杖) is read as YOUR_TOKEN. The English page must
// hold the two Quadlet units (with and without root), the one without root wanted by default.target alone; every way to
// install must have its four steps (install, check, remove the token, uninstall), the last with a command or, on Android, the
// module's own removal; and every container the page starts must have the name the other commands use.
//   node scripts/check-install-code.ts      part of `pnpm run check`; exit 1 naming the page and the block
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url))
const PAGES = ['nodes/install.md', 'zh-cn/nodes/install.md', 'zh-tw/nodes/install.md', 'ja/nodes/install.md', 'ko/nodes/install.md',
  'es/nodes/install.md', 'ru/nodes/install.md', 'pt-br/nodes/install.md']
const TOKEN = /你的令牌|你的權杖/g

/** The page's fenced code blocks, in order, each starting with its fence line. */
export function codeOf(md: string): string[] {
  const out: string[] = []
  let body: string[] | null = null
  for (const line of md.split('\n')) {
    const t = line.trim()
    if (body !== null) {
      if (t === '```') {
        out.push(body.join('\n'))
        body = null
      } else {
        body.push(line)
      }
      continue
    }
    if (t.startsWith('```')) body = [t]
  }
  return out
}

const read = (page: string) => readFileSync(join(root, page), 'utf8').replace(TOKEN, 'YOUR_TOKEN')
const problems: string[] = []
const want = codeOf(read(PAGES[0]!))
const units = want.filter((b) => b.startsWith('```ini'))
if (units.length !== 2) {
  problems.push(`${PAGES[0]}: ${units.length} Quadlet units (\`\`\`ini blocks), want 2 (with and without root)`)
} else {
  // The user's systemd instance has no multi-user.target: the unit without root is wanted by default.target alone.
  const wanted = (u: string) => u.split('\n').filter((l) => l.startsWith('WantedBy='))
  const [root, user] = [wanted(units[0]!), wanted(units[1]!)]
  if (root.join() !== 'WantedBy=multi-user.target default.target') {
    problems.push(`${PAGES[0]}: the Quadlet unit with root has ${JSON.stringify(root)}, want WantedBy=multi-user.target default.target`)
  }
  if (user.join() !== 'WantedBy=default.target') {
    problems.push(`${PAGES[0]}: the Quadlet unit without root has ${JSON.stringify(user)}, want WantedBy=default.target (a user's systemd has no multi-user.target)`)
  }
}
// The steps of each way, by the ids of their headings (check-anchors.ts: the same in every language).
const english = read(PAGES[0]!)
const WAYS = ['linux', 'packages', 'docker', 'compose', 'podman', 'podman-rootless', 'macos', 'openwrt', 'merlin', 'android']
for (const way of WAYS) {
  const at = ['install', 'check', 'token', 'uninstall'].map((step) => english.indexOf(` {#${way}-${step}}`))
  if (at.some((n) => n < 0) || at.some((n, i) => i > 0 && n < at[i - 1]!)) problems.push(`${PAGES[0]}: ${way} has not its four steps in order (install, check, token, uninstall)`)
  const end = english.indexOf('\n#', at[3]! + 1)
  if (way !== 'android' && !codeOf(english.slice(at[3]!, end < 0 ? undefined : end)).length) problems.push(`${PAGES[0]}: no command to uninstall ${way}`)
}
for (const b of want) {
  if (/(?:docker|podman) run /.test(b) && !b.includes(' --name cloudme-test-agent ')) problems.push(`${PAGES[0]}: a container without --name cloudme-test-agent:\n${b}`)
}
for (const page of PAGES.slice(1)) {
  const got = codeOf(read(page))
  if (got.length !== want.length) {
    problems.push(`${page}: ${got.length} code blocks, the English page has ${want.length}`)
    continue
  }
  got.forEach((b, i) => {
    if (b !== want[i]) problems.push(`${page}: code block ${i + 1} differs from the English page's:\n${b}\n--- English:\n${want[i]}`)
  })
}
if (problems.length) {
  for (const p of problems) console.error(`install-code: ${p}`)
  process.exit(1)
}
console.log(`install-code: ${PAGES.length} pages, ${want.length} code blocks each, the same in every language`)

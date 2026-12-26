// The API check in the docs (guide/api-check.md and the passages on other pages), behind its switch (.vitepress/switches.mts).
//   node scripts/check-api-check.ts           the sources: the blocks are balanced in both states, no page speaks of the tool while the switch is off, and
//                                             the numbers of the guide are the service's, in every language: part of `pnpm run check`
//   node scripts/check-api-check.ts <dist>    a build: the page is there in every language, or, while the switch is off, nothing speaks of the tool:
//                                             part of `pnpm run check:dist`
// The numbers come from agent/proto and server/internal, which the public repository has in part only: there they are not compared.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { OPEN } from '../.vitepress/switches.mts'
import DOCS_WORDS from '../.vitepress/docs-words.json' with { type: 'json' }
import { DOCS_LOCALES } from '../.vitepress/locales.gen.mts'
import { selectBlocks } from '../.vitepress/open-source-blocks.mts'

const root = fileURLToPath(new URL('..', import.meta.url))
const repo = join(root, '../..')
const PAGE = 'guide/api-check'
const problems: string[] = []
const dist = process.argv[2]

function* files(dir: string, skip: readonly string[], ends: RegExp): Generator<string> {
  for (const name of readdirSync(dir)) {
    if (skip.includes(name)) continue
    const p = join(dir, name)
    if (statSync(p).isDirectory()) yield* files(p, skip, ends)
    else if (ends.test(name)) yield p
  }
}

/** The tool's name in each language, as the sidebar has it, and what no text about it does without. */
const names = [...new Set(DOCS_LOCALES.map((l) => (DOCS_WORDS as unknown as Record<string, { sidebar: { pages: Record<string, string> } }>)[l.tag]!.sidebar.pages[PAGE]!))]
const escaped = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
const MENTION = new RegExp(`${names.map(escaped).join('|')}|comprobaciones de API|verificações de API|проверки API|guide/api-check|\\./api-check|cloudme-test-verify|X-CloudMe-Test|settings_expired|list-domains`, 'i')

if (dist) {
  if (OPEN['api-check']) {
    for (const l of DOCS_LOCALES) if (!existsSync(join(dist, l.path, `${PAGE}.html`))) problems.push(`${join(dist, l.path, PAGE)}.html: missing, build first`)
  } else {
    for (const f of files(dist, [], /\.(html|js|json|xml|txt|md)$/)) {
      const m = MENTION.exec(readFileSync(f, 'utf8'))
      if (m) problems.push(`${relative(process.cwd(), f)}: speaks of the API check ("${m[0]}"), which is not open to everybody`)
    }
  }
} else {
  for (const f of files(root, ['node_modules', '.vitepress', 'scripts', 'public'], /\.md$/)) {
    const name = relative(root, f)
    if (name.endsWith(`${PAGE}.md`) || name === 'README.md') continue
    // The reference is generated for one state (gen-api.mjs looks through it itself).
    if (/(^|\/)api\/(reference|tests|nodes|monitors|account|community)\.md$/.test(name)) continue
    const src = readFileSync(f, 'utf8')
    for (const open of [false, true]) {
      for (const on of [false, true]) {
        try {
          const page = selectBlocks(src, { ...OPEN, 'open-source': open, 'api-check': on }, name)
          const line = on ? undefined : page.split('\n').find((x) => MENTION.test(x))
          if (line && open) problems.push(`${name}: speaks of the API check outside an api-check block: ${line.slice(0, 120)}`)
        } catch (e) {
          if (!problems.includes((e as Error).message)) problems.push((e as Error).message)
        }
      }
    }
  }
  numbers()
}

/** The numbers of a text but 1, which some languages write as a word, sorted: thousands grouped by a comma, a point or a space. */
function numbersOf(text: string): string {
  const plain = text.replace(/`[^`]*`|\]\([^)]*\)|\{#[^}]*\}/g, ' ').replace(/(?<=\b\d{1,3})[ .,\u00a0\u202f](?=\d{3}(?!\d))/g, '')
  return [...plain.matchAll(/\d+/g)].map((m) => Number(m[0])).filter((n) => n !== 1).sort((a, b) => a - b).join(' ')
}

function numbers(): void {
  const SRC = {
    api: 'server/internal/apitypes/apicheck.go', check: 'server/internal/tests/apicheck.go', kept: 'server/internal/tests/apisecrets.go', domains: 'server/internal/domains/service.go',
    table: 'server/migrations/pg/00242_api_check.sql',
  }
  if (!Object.values(SRC).every((f) => existsSync(join(repo, f)))) return
  const src = Object.fromEntries(Object.entries(SRC).map(([k, f]) => [k, readFileSync(join(repo, f), 'utf8')])) as Record<keyof typeof SRC, string>
  const one = (where: keyof typeof SRC, re: RegExp): number => {
    const m = re.exec(src[where])
    if (!m) throw new Error(`check-api-check: ${SRC[where]} has nothing like ${re.source}`)
    return m.slice(1).filter(Boolean).reduce((a, b) => a * Number(b), 1)
  }
  const max = (name: string) => one('api', new RegExp(`\\b${name}\\s*=\\s*(\\d+)`))
  const sorted = (...n: number[]) => n.filter((x) => x !== 1).sort((a, b) => a - b).join(' ')
  const hours = one('kept', /APISecretsFor\s*=\s*(\d+) \* time\.Hour/)
  const days = one('kept', /APIAnswersFor\s*=\s*(\d+) \* 24 \* time\.Hour/)
  const timeouts = /TimeoutMs\s+int\s+`[^`]*minimum:"(\d+)" maximum:"(\d+)" doc:"[^"]*; (\d+) when left out/.exec(src.api)
  if (!timeouts) throw new Error(`check-api-check: ${SRC.api} has no limits of timeout_ms`)
  const [least, most, usual] = timeouts.slice(1).map((x) => Number(x) / 1000) as [number, number, number]
  /** The rows of the two tables with numbers, and the numbers of the text under a heading. */
  const LIMITS = [
    sorted(one('table', /\('api', (\d+), false\)/)), sorted(max('MaxAPIWriteNodes')), sorted(one('check', /\bWritesPerAccount\s*=\s*(\d+)/)),
    sorted(one('check', /\bWritesPerDomain\s*=\s*(\d+)/)), sorted(max('MaxAPIURL')), sorted(max('MaxAPIHeaders'), max('MaxAPIHeaderValue')),
    sorted(max('MaxAPIBody') / 1024), sorted(max('MaxAPIChecks')), sorted(least, most, usual), sorted(one('api', /MaxRedirects\s+int\s+`[^`]*maximum:"(\d+)"/)), sorted(max('MaxDomains')),
  ]
  const KEPT = [sorted(hours), sorted(days), '']
  const PROOF = sorted(one('domains', /missingLimit\s*=\s*(\d+)/), one('domains', /provenFor\s*=\s*(\d+) \* time\.Hour/), one('domains', /unclearLimit\s*=\s*(\d+) \* 24 \* time\.Hour/))
  // The queue's 24 hours and the backups' 5 to 6 weeks are the privacy policy's.
  const KEPT_TEXT = sorted(max('MaxAPIExcerpt') / 1024, 24, 5, 6, hours)
  let example = ''
  for (const l of DOCS_LOCALES) {
    const name = `${l.path ? `${l.path}/` : ''}${PAGE}.md`
    const page = readFileSync(join(root, name), 'utf8')
    const part = (id: string): string => new RegExp(`^#{2,3} .*\\{#${id}\\}\\n([\\s\\S]*?)(?=^#{2,3} |(?![\\s\\S]))`, 'm').exec(page)?.[1] ?? ''
    const rows = (id: string) => part(id).split('\n').filter((x) => x.startsWith('| ')).slice(1).map((x) => x.split('|').slice(2, -1).join(' '))
    const same = (what: string, got: string, want: string) => { if (got !== want) problems.push(`${name}: ${what} has the numbers ${got || 'none'}, the service ${want || 'none'}`) }
    for (const [id, want] of [['limits', LIMITS], ['kept', KEPT]] as const) {
      const got = rows(id)
      if (got.length !== want.length) problems.push(`${name}: the table under {#${id}} has ${got.length} rows, want ${want.length}`)
      else want.forEach((w, i) => same(`row ${i + 1} under {#${id}}`, numbersOf(got[i]!), w))
    }
    same('the text under {#proof}', numbersOf(part('proof')), PROOF)
    same('the text under {#kept}', numbersOf(part('kept').split('\n').filter((x) => !x.startsWith('|')).join('\n')), KEPT_TEXT)
    const code = /```sh\n([\s\S]*?)```/.exec(part('api'))?.[1] ?? ''
    example ||= code
    if (!code || code !== example) problems.push(`${name}: the command under {#api} is not the English page's`)
  }
}

if (problems.length) {
  for (const p of problems) console.error(`check-api-check: ${p}`)
  process.exit(1)
}
console.log(`check-api-check: ok (the switch is ${OPEN['api-check'] ? 'on' : 'off'}; ${dist ? `${dist} fits it` : `the pages in both states, the guide in ${DOCS_LOCALES.length} languages`})`)

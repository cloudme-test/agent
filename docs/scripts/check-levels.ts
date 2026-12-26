// What the docs say of the contributor levels and of what a node earns has the numbers the service has, in every language (guide/limits.md,
// guide/levels.md, nodes/rules.md), and the site's
// names (ui/locales). The numbers come from the tiers (server/migrations/pg), the defaults of the community parameters, the medals' grades and the rules
// of the daily check (server/internal): one changed there fails here until the pages follow.
// The public repository has none of those sources: there is nothing to compare there.
//   node scripts/check-levels.ts      part of `pnpm run check`; exits 1 with every difference
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { DOCS_LOCALES } from '../.vitepress/locales.gen.mts'

const root = fileURLToPath(new URL('..', import.meta.url))
const repo = join(root, '../..')
const at = (path: string) => join(repo, path)
const SRC = {
  params: at('server/internal/community/params/params.go'), first: at('server/migrations/pg/00001_init.sql'), levels: at('server/migrations/pg/00240_contributor_levels.sql'),
  medals: at('server/internal/apitypes/enums.go'), days: at('server/internal/community/economy/contributor_days.go'), ranking: at('server/internal/community/economy/ranking.go'),
  subnets: at('server/internal/community/economy/subnets.go'),
  examples: at('server/internal/httpapi/examples.json'),
}
if (!Object.values(SRC).every((f) => existsSync(f))) {
  console.log('check-levels: the sources are not in this repository, nothing to compare')
  process.exit(0)
}
const read = (f: string) => readFileSync(f, 'utf8')
const problems: string[] = []
const go = read(SRC.params)
const found = (m: RegExpExecArray | null, what: string): string => {
  if (!m) throw new Error(`check-levels: no ${what} in the sources`)
  return m[1]!
}
/** A parameter's default. */
const param = (name: string) => Number(found(new RegExp(`\\b${name}:\\s*([\\d.]+)`).exec(go), `default of ${name}`))
const rules = read(SRC.days) + read(SRC.ranking) + read(SRC.subnets)
/** A constant of the daily check. */
const rule = (name: string) => Number(found(new RegExp(`\\b${name}\\s*=\\s*([\\d.]+)`).exec(rules), `constant ${name}`))

/** The tiers' rows of the levels, the lowest first: the columns of the migrations' INSERT. */
const tiers = [...`${read(SRC.first)}${read(SRC.levels).split('-- +goose Down')[0]}`.matchAll(/\('contributor[2-8]?',([^)]*)\)/g)].map((m) => m[1]!.split(',').map((x) => x.trim())).filter((r) => r.length === 13)
const LEVELS = 8
if (tiers.length !== LEVELS) throw new Error(`the migrations have ${tiers.length} rows of contributor tiers, want ${LEVELS}`)
/** What the grades of the medals take, by the constant's words ("steady" of BadgeSteady), in the order of the table. */
const grades = [...found(/var BadgeNeeds = [^{]*\{([\s\S]*?)\n\}/.exec(read(SRC.medals)), 'BadgeNeeds').matchAll(/Badge\w+:\s*\{([^}]*)\}/g)].map((m) => m[1]!.split(',').map((x) => Number(x.replaceAll('_', ''))))
const shows = (JSON.parse(read(SRC.examples)) as { 'get-contributor-level': { response: { levels: { level: number; shows: string[] }[] } } })['get-contributor-level'].response.levels
const linkLevel = shows.find((x) => x.shows.includes('link'))!.level

/** The numbers of a text: thousands grouped by a comma, a point or a space, decimals with a point or a comma; the names IPv4 and IPv6, prefix lengths and addresses are none. */
function numbersOf(text: string): number[] {
  const plain = text.replace(/IPv[46]|\]\([^)]*\)|\{#[^}]*\}|(?<=\s)\/(?:24|48)\b/g, ' ').replace(/(?<=\b\d{1,3})[ .,\u00a0\u202f](?=\d{3}(?!\d))/g, '')
  return [...plain.matchAll(/\d+(?:[.,]\d+)?/g)].map((m) => Number(m[0].replace(',', '.')))
}
const cellsOf = (text: string) => text.split('\n').filter((x) => x.startsWith('| ')).map((row) => row.split('|').slice(1, -1).map((x) => x.trim()))
const prose = (text: string) => text.split('\n').filter((x) => !x.startsWith('|')).join('\n')
const pct = (x: number) => Math.round(x * 1000) / 10
const window = param('ContributorWindowDays')
const full = param('ContributorFullOnline')
const TYPES = [['idc', 'TypeIDC'], ['home', 'TypeHome'], ['mobile', 'TypeMobile']] as const
/** The numbers each part of the page says, all of them and no other. A small count in words ("one node") may be a figure in some languages: 1 to 3 and 8 levels. */
const SAYS: Readonly<Record<string, readonly number[]>> = {
  levels: [180], // a credit's life, as the page of the node rules has it
  score: [window, pct(full), window * full, param('TrustedMinReliability'), param('ContributorIDCPerNetwork'), param('SubnetMaxNodes'), rule('subnetDays'), param('ContributorGraceDays')],
  medals: [12, pct(rule('fullMonth')), window, rule('founders'), rule('annualDays'), 2026],
  ranking: [window, rule('newDays'), rule('boardMax'), param('RankingMinPublic')],
  public: [linkLevel],
}
const SMALL = [1, 2, 3, LEVELS]

for (const l of DOCS_LOCALES) {
  const dir = l.path ? `${l.path}/` : ''
  const site = JSON.parse(read(at(`ui/locales/${l.tag}.json`)))
  const named = (key: 'title' | 'holder', n: number) => (site.level[key] as string).replace('{n}', String(n)).replace('{name}', site.level[`name${n}`])
  let name = `${dir}guide/limits.md`
  const want = (what: string, got: unknown, expected: unknown) => {
    if (JSON.stringify(got) !== JSON.stringify(expected)) problems.push(`${name}: ${what}: ${JSON.stringify(got)}, want ${JSON.stringify(expected)}`)
  }
  const plans = cellsOf(read(join(root, name)))
  for (const [i, [, q5, q7, , trace, concurrent, batch, monitors, interval, nodes, , history]] of tiers.entries()) {
    const row = plans.find((c) => c[0] === named('holder', i + 1))
    if (!row) problems.push(`${name}: no row "${named('holder', i + 1)}" in the table of plans`)
    else want(`the row "${row[0]}"`, [1, 2, 4, 5, 6, 7, 9].map((c) => numbersOf(row[c]!)), [[+q5!], [+q7!], [+trace!], [+concurrent!], [+batch!], [+monitors!, +interval! / 60, +nodes!], [+history!]])
  }

  name = `${dir}guide/levels.md`
  if (!existsSync(join(root, name))) {
    problems.push(`${name}: missing`)
    continue
  }
  const page = read(join(root, name))
  const parts = Object.fromEntries(page.split('\n## ').slice(1).map((x) => [/\{#([a-z-]+)\}/.exec(x)?.[1] ?? '', x]))
  const table = (id: string) => cellsOf(parts[id] ?? '').slice(1)
  want('the levels', table('levels').map((c) => c[0]), tiers.map((_, i) => named('title', i + 1)))
  want('what a level takes and pays', table('levels').slice(1).map((c) => [...numbersOf(c[1]!), ...numbersOf(c[2]!)]), tiers.slice(1).map((_, i) => [param(`ContributorLevel${i + 2}`), param(`ContributorReward${i + 2}`)]))
  // Level 1 asks for one node online enough of seven days (the check's own window, no parameter) and pays nothing.
  const first = numbersOf(table('levels')[0]?.[1] ?? '')
  for (const n of [pct(param('ContributorOnline')), 7]) if (!first.includes(n)) problems.push(`${name}: what level 1 takes does not say ${n}`)
  want('what a level shows', table('levels').map((c) => c[3]), shows.map((x) => x.shows.map((k) => site.web.account.level.perk[k]).join(' ') || '—'))
  want('the types of nodes', table('score').map((c) => [c[0], ...numbersOf(c.slice(1).join(' | '))]), TYPES.map(([key, p]) => [site.nodeType[key], param(p), window * param(p)]))
  want('the medals', table('medals').map((c) => [c[0], c[1]]), Object.keys(site.medal.name).map((k) => [site.medal.name[k], site.medal.about[k]]))
  // Whole years are said as years.
  want('the medals\' grades', table('medals').slice(0, grades.length).map((c) => numbersOf(c[2]!)), grades.map((g, i) => g.map((v) => (i === 0 && v % 365 === 0 ? v / 365 : v))))
  for (const [id, known] of Object.entries(SAYS)) {
    const said = new Set(numbersOf(prose(parts[id] ?? '')))
    for (const n of known) if (!said.has(n)) problems.push(`${name}: the part {#${id}} does not say ${n}`)
    for (const n of said) if (!known.includes(n) && !SMALL.includes(n)) problems.push(`${name}: the part {#${id}} says ${n}, which is none of the service's numbers`)
  }
  // What a node earns: the terms of service say that the rates are in the docs.
  name = `${dir}nodes/rules.md`
  const rates = cellsOf(read(join(root, name)).split('\n### ').find((x) => /^[^\n]*\{#rates\}/.test(x))?.split('\n## ')[0] ?? '').slice(1)
  want('the rates', rates.map((c) => numbersOf(c.join(' | '))), [
    [], [param('ScarcityMin'), param('ScarcityMax')], ...TYPES.map(([, p]) => [param(p)]), [param('IPv6Bonus')], [param('OnlineHourly')], [param('QualityMin')], [param('SubnetMaxNodes'), param('SubnetMaxNodes')],
  ])
  want('the types of nodes in the rates', rates.slice(2, 2 + TYPES.length).map((c) => c[0]), TYPES.map(([key]) => site.nodeType[key]))
  name = `${dir}guide/levels.md`

  const link = `[${site.web.account.nav.level}](https://www.cloud.me${l.path ? `/${l.path}` : ''}/account/level)`
  if (!page.includes(link)) problems.push(`${name}: no link to "${site.web.account.nav.level}", by the site's name`)
}
if (problems.length) {
  for (const p of problems) console.error(`check-levels: ${p}`)
  process.exit(1)
}
console.log(`check-levels: ok (the contributor levels, medals, the ranking and the rates have the service's numbers and names in ${DOCS_LOCALES.length} languages)`)

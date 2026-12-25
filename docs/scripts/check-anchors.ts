// The headings of the pages for hosts have the same ids in every language, so that a link to one works in all of them (the site links to them
// from the token dialog, the home page and the community page). On the pages below every heading but the title has an id of its own in
// braces, and every language has the English page's, in its order; LINKED lists the ones the site links to, which never change their name.
//   node scripts/check-anchors.ts           the sources: part of `pnpm run check`
//   node scripts/check-anchors.ts <dist>    the built pages: each id is there once, and so are the ids of before (.vitepress/old-ids.mts):
//                                           part of `pnpm run check:dist`
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { API_CHECK } from '../.vitepress/api-check.mts'
import { DOCS_LOCALES } from '../.vitepress/locales.gen.mts'
import { OLD_IDS } from '../.vitepress/old-ids.mts'

const PAGES = ['nodes/install', 'nodes/android', 'nodes/upgrades', 'nodes/rules', 'guide/levels', 'guide/api-check']
const LINKED: Record<string, string[]> = {
  'nodes/install': ['linux', 'packages', 'docker', 'compose', 'podman', 'openwrt', 'merlin', 'android'],
  'nodes/rules': ['rewards', 'trial', 'limits'],
  'guide/levels': ['levels', 'score', 'medals', 'ranking', 'public'],
}
const root = fileURLToPath(new URL('..', import.meta.url))
const dist = process.argv[2]
const problems: string[] = []

/** The ids of a page's headings (## and deeper), in order; a heading without one as "(none) <heading>". */
function idsOf(md: string): string[] {
  const out: string[] = []
  let fence = false
  for (const line of md.split('\n')) {
    if (/^\s*```/.test(line)) fence = !fence
    if (fence || !/^#{2,6} /.test(line)) continue
    out.push(/ \{#([a-z0-9-]+)\}$/.exec(line)?.[1] ?? `(none) ${line}`)
  }
  return out
}

for (const page of PAGES) {
  const want = idsOf(readFileSync(join(root, `${page}.md`), 'utf8'))
  if (new Set(want).size !== want.length) problems.push(`${page}.md: an id twice`)
  for (const id of LINKED[page] ?? []) if (!want.includes(id)) problems.push(`${page}.md: no heading {#${id}}, which the site links to`)
  for (const l of DOCS_LOCALES) {
    const name = `${l.path ? `${l.path}/` : ''}${page}`
    const got = idsOf(readFileSync(join(root, `${name}.md`), 'utf8'))
    for (const id of got.filter((x) => x.startsWith('(none)'))) problems.push(`${name}.md: a heading without a fixed id: ${id.slice(7)}`)
    if (got.join() !== want.join()) problems.push(`${name}.md: the headings' ids are not the English page's: ${got.join(' ')}\n  want ${want.join(' ')}`)
    // The page about the API check is in no build while its switch is off (.vitepress/api-check.mts).
    if (!dist || (page === 'guide/api-check' && !API_CHECK)) continue
    const file = join(dist, `${name}.html`)
    if (!existsSync(file)) {
      problems.push(`${file}: missing, build first`)
      continue
    }
    const html = readFileSync(file, 'utf8')
    for (const id of [...want, ...Object.values(OLD_IDS[page] ?? {}).flat()]) {
      const n = html.split(` id="${id}"`).length - 1
      if (n !== 1) problems.push(`${name}.html: id="${id}" ${n} times, want once`)
    }
  }
}
for (const [page, ids] of Object.entries(OLD_IDS)) {
  const now = idsOf(readFileSync(join(root, `${page}.md`), 'utf8'))
  for (const [id, old] of Object.entries(ids)) {
    if (!now.includes(id)) problems.push(`.vitepress/old-ids.mts: ${page} has no heading {#${id}}`)
    for (const o of old) if (now.includes(o)) problems.push(`.vitepress/old-ids.mts: ${page}: ${o} is a heading's id again`)
  }
}
if (problems.length) {
  for (const p of problems) console.error(`check-anchors: ${p}`)
  process.exit(1)
}
console.log(`check-anchors: ok (${PAGES.length} pages, the same heading ids in ${DOCS_LOCALES.length} languages${dist ? ', each once in the build, the ids of before too' : ''})`)

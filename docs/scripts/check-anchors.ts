// The headings of the pages for hosts have the same ids in every language, so that a link to one works in all of them (the site links to them
// from the token dialog, the home page and the community page). On the pages below every heading but the title has an id of its own in
// braces, and every language has the English page's, in its order; LINKED lists the ones the site links to, which never change their name.
//   node scripts/check-anchors.ts           the sources: part of `pnpm run check`
//   node scripts/check-anchors.ts <dist>    the built pages: each id is there once, and so are the ids of before (.vitepress/old-ids.mts); and every
//                                           link of the docs to a place in a page of the docs (#...) finds it: part of `pnpm run check:dist`
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { selectOpenSource } from '../.vitepress/open-source-blocks.mts'
import { OPEN_SOURCE } from '../.vitepress/open-source.mts'
import { CLOSED_PAGES } from '../.vitepress/switches.mts'
import { DOCS_LOCALES } from '../.vitepress/locales.gen.mts'
import { OLD_IDS } from '../.vitepress/old-ids.mts'

const PAGES = ['nodes/install', 'nodes/macos', 'nodes/android', 'nodes/upgrades', 'nodes/rules', 'guide/limits', 'guide/levels', 'guide/api-check', 'faq']
const LINKED: Record<string, string[]> = {
  'nodes/install': ['linux', 'packages', 'docker', 'compose', 'podman', 'macos', 'openwrt', 'merlin', 'android'],
  'nodes/rules': ['rewards', 'rates', 'trial', 'limits'],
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
  const source = readFileSync(join(root, `${page}.md`), 'utf8')
  const want = idsOf(source)
  // A build has the headings of its state only: those of a closed switch are not in it (open-source-blocks.mts).
  const built = idsOf(selectOpenSource(source, OPEN_SOURCE, `${page}.md`))
  if (new Set(want).size !== want.length) problems.push(`${page}.md: an id twice`)
  for (const id of LINKED[page] ?? []) if (!want.includes(id)) problems.push(`${page}.md: no heading {#${id}}, which the site links to`)
  for (const l of DOCS_LOCALES) {
    const name = `${l.path ? `${l.path}/` : ''}${page}`
    const got = idsOf(readFileSync(join(root, `${name}.md`), 'utf8'))
    for (const id of got.filter((x) => x.startsWith('(none)'))) problems.push(`${name}.md: a heading without a fixed id: ${id.slice(7)}`)
    if (got.join() !== want.join()) problems.push(`${name}.md: the headings' ids are not the English page's: ${got.join(' ')}\n  want ${want.join(' ')}`)
    // What is not open to everybody yet is in no build (.vitepress/switches.mts).
    if (!dist || CLOSED_PAGES.includes(page)) continue
    const file = join(dist, `${name}.html`)
    if (!existsSync(file)) {
      problems.push(`${file}: missing, build first`)
      continue
    }
    const html = readFileSync(file, 'utf8')
    for (const id of want.filter((x) => !built.includes(x))) if (html.includes(` id="${id}"`)) problems.push(`${name}.html: id="${id}", whose switch is closed`)
    for (const id of [...built, ...Object.values(OLD_IDS[page] ?? {}).flat()]) {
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
let links = 0
if (dist) {
  // A heading was renamed and a link to it kept the old name (TLS 检测, #tls-检查): VitePress looks for dead pages only.
  const decode = (s: string): string => { try { return decodeURIComponent(s) } catch { return s } }
  const pages = new Map((readdirSync(dist, { recursive: true }) as string[]).filter((f) => f.endsWith('.html')).map((f) => [f.replaceAll('\\', '/').replace(/(^|\/)index\.html$/, '$1').replace(/\.html$/, ''), readFileSync(join(dist, f), 'utf8')]))
  const ids = new Map([...pages].map(([key, html]) => [key, new Set([...html.matchAll(/\sid="([^"]*)"/g)].map((m) => m[1]!))]))
  for (const [key, html] of pages) {
    for (const [, href] of html.matchAll(/<a\b[^>]*\shref="([^"]*#[^"]*)"/g)) {
      const to = new URL(href!.replaceAll('&amp;', '&'), `https://docs.example/docs/${key}`)
      if (to.origin !== 'https://docs.example' || !to.pathname.startsWith('/docs/') || to.hash.length < 2) continue
      links++
      const page = decode(to.pathname.slice('/docs/'.length)).replace(/\.html$/, '')
      const id = decode(to.hash.slice(1))
      if (!ids.get(page)?.has(id)) problems.push(`${key || 'index'}.html: a link to ${page || 'index'}#${id}, which is not there`)
    }
  }
  if (links < 1000) problems.push(`only ${links} links to a place in a page: is this the build?`)
}
if (problems.length) {
  for (const p of problems) console.error(`check-anchors: ${p}`)
  process.exit(1)
}
console.log(`check-anchors: ok (${PAGES.length} pages, the same heading ids in ${DOCS_LOCALES.length} languages${dist ? `, each once in the build, the ids of before too; ${links} links to a place in a page find it` : ''})`)

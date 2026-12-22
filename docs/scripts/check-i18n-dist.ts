// Checks the language links of a built docs site:
//   node scripts/check-i18n-dist.ts <dist>
// Every docs language has exactly the same pages (the edge sends a reader to a page in their language when that
// language's home page exists, without looking for the page itself). Every page (not 404.html) has <html lang dir> of
// its language, exactly one canonical (its own absolute URL) and one hreflang alternate per docs language that has the
// page plus x-default (the English page); 404.html has none; the nav links back to the main site in the page's
// language; sitemap.xml lists every page once with the same alternates.
// The languages come from .vitepress/locales.gen.mts. Exit 1 on a problem. Part of `pnpm run check:dist`.
import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { DEFAULT_TAG, DOCS_LOCALES, SITE_PREFIX, type DocsLocale } from '../.vitepress/locales.gen.mts'

const SITE = 'https://www.cloud.me'
const DOCS = `${SITE}/docs/`
const dist = process.argv[2]
if (!dist || process.argv.length !== 3) {
  console.error('usage: check-i18n-dist.ts <dist>')
  process.exit(2)
}
if (!existsSync(join(dist, 'index.html'))) {
  console.error(`check-i18n-dist: ${dist}: no index.html, build first`)
  process.exit(1)
}
const problems: string[] = []
const root = DOCS_LOCALES.find((l) => l.path === '')!
if (!root || root.tag !== DEFAULT_TAG) problems.push(`locales.gen.mts: the root language is not ${DEFAULT_TAG}`)
const dirOf = (l: DocsLocale): string => (l.path ? `${l.path}/` : '')

// Clean URL below /docs/ of an HTML file: index.html → '', guide/index.html → 'guide/', guide/tools.html → 'guide/tools'.
const keyOf = (file: string): string => file.replace(/(^|\/)index\.html$/, '$1').replace(/\.html$/, '')
const pages = (readdirSync(dist, { recursive: true }) as string[])
  .map((f) => f.split('\\').join('/'))
  .filter((f) => f.endsWith('.html') && f !== '404.html')
  .sort()
const keys = new Set(pages.map(keyOf))

function split(key: string): [DocsLocale, string] {
  const first = key.split('/')[0]
  const l = DOCS_LOCALES.find((d) => d.path !== '' && d.path === first)
  return l ? [l, key.slice(dirOf(l).length)] : [root, key]
}

// The same pages in every language. The edge's language negotiation sends a reader of an unprefixed page to the same
// page under their language's prefix when the live release has that language's home page; it does not look for the page
// itself, so a page missing in one language would send its readers to a 404.
const pagesOf = new Map<string, Set<string>>(DOCS_LOCALES.map((l) => [l.tag, new Set<string>()]))
for (const key of keys) {
  const [l, rest] = split(key)
  pagesOf.get(l.tag)?.add(rest)
}
const rootPages = pagesOf.get(DEFAULT_TAG) ?? new Set<string>()
for (const l of DOCS_LOCALES) {
  if (l.path === '') continue
  const own = pagesOf.get(l.tag) ?? new Set<string>()
  const show = (rests: string[]): string => rests.sort().map((r) => `/docs/${dirOf(l)}${r}`).join(', ')
  const missing = [...rootPages].filter((r) => !own.has(r))
  const extra = [...own].filter((r) => !rootPages.has(r))
  if (missing.length) problems.push(`${l.tag} lacks ${show(missing)}: every docs language must have the same pages as ${DEFAULT_TAG} (the edge redirects to a language when it has its home page, without looking for the page)`)
  if (extra.length) problems.push(`${l.tag} has ${show(extra)}, which ${DEFAULT_TAG} has not: every docs language must have the same pages`)
}

function expected(key: string): string[] {
  const [, rest] = split(key)
  const out = DOCS_LOCALES.filter((l) => keys.has(dirOf(l) + rest)).map((l) => `${l.hreflang} ${DOCS}${dirOf(l)}${rest}`)
  if (keys.has(rest)) out.push(`x-default ${DOCS}${rest}`)
  return out.sort()
}

const attrs = (tag: string): Record<string, string> =>
  Object.fromEntries([...tag.matchAll(/([a-zA-Z:-]+)="([^"]*)"/g)].map((m) => [m[1].toLowerCase(), m[2].replace(/&amp;/g, '&')]))
const links = (html: string): Record<string, string>[] => [...html.matchAll(/<link\b[^>]*>/gi)].map((m) => attrs(m[0]))

for (const file of pages) {
  const html = readFileSync(join(dist, file), 'utf8')
  const key = keyOf(file)
  const [l, rest] = split(key)
  const head = html.slice(0, html.indexOf('</head>'))
  const htmlTag = attrs(/<html\b[^>]*>/i.exec(html)?.[0] ?? '')
  if (htmlTag.lang !== l.tag || htmlTag.dir !== l.dir) problems.push(`${file}: <html lang="${htmlTag.lang}" dir="${htmlTag.dir}">, want ${l.tag} ${l.dir}`)
  const canon = links(head).filter((a) => a.rel === 'canonical').map((a) => a.href)
  if (canon.length !== 1 || canon[0] !== `${DOCS}${dirOf(l)}${rest}`) problems.push(`${file}: canonical ${JSON.stringify(canon)}, want ${DOCS}${dirOf(l)}${rest}`)
  const alt = links(head).filter((a) => a.rel === 'alternate' && a.hreflang).map((a) => `${a.hreflang} ${a.href}`).sort()
  const want = expected(key)
  if (JSON.stringify(alt) !== JSON.stringify(want)) problems.push(`${file}: hreflang ${JSON.stringify(alt)}, want ${JSON.stringify(want)}`)
  const site = `${SITE}${SITE_PREFIX[l.tag] ?? ''}/`
  if (!html.includes(`href="${site}"`)) problems.push(`${file}: no link back to the main site in its language (${site})`)
}
const notFound = readFileSync(join(dist, '404.html'), 'utf8')
if (links(notFound).some((a) => a.rel === 'canonical' || (a.rel === 'alternate' && a.hreflang))) problems.push('404.html: has a canonical or hreflang link')

// sitemap.xml: <url><loc>…</loc><xhtml:link rel="alternate" hreflang="…" href="…"/>…</url>
const sitemapFile = join(dist, 'sitemap.xml')
if (!existsSync(sitemapFile)) {
  problems.push('sitemap.xml is missing')
} else {
  const xml = readFileSync(sitemapFile, 'utf8')
  const seen = new Set<string>()
  for (const [, body] of xml.matchAll(/<url>([\s\S]*?)<\/url>/g)) {
    const loc = /<loc>([^<]*)<\/loc>/.exec(body)?.[1].replace(/&amp;/g, '&') ?? ''
    if (!loc.startsWith(DOCS)) {
      problems.push(`sitemap.xml: <loc>${loc}</loc> is not under ${DOCS}`)
      continue
    }
    const key = loc.slice(DOCS.length)
    if (seen.has(key)) problems.push(`sitemap.xml: ${loc} twice`)
    seen.add(key)
    if (!keys.has(key)) problems.push(`sitemap.xml: ${loc} is no page of the build`)
    const alt = [...body.matchAll(/<xhtml:link\b[^>]*>/g)].map((m) => attrs(m[0])).map((a) => `${a.hreflang} ${a.href}`).sort()
    if (JSON.stringify(alt) !== JSON.stringify(expected(key))) problems.push(`sitemap.xml: ${loc}: links ${JSON.stringify(alt)}, want ${JSON.stringify(expected(key))}`)
  }
  for (const k of keys) if (!seen.has(k)) problems.push(`sitemap.xml lacks ${DOCS}${k}`)
}

if (problems.length) {
  for (const p of problems) console.error(`check-i18n-dist: ${p}`)
  process.exit(1)
}
console.log(`check-i18n-dist: ${pages.length} pages in ${DOCS_LOCALES.length} languages: the same pages in each, lang, canonical, hreflang, site link and sitemap.xml ok`)

// The docs' search in the built site: the words a reader types must find their pages, in Chinese and Japanese as in the languages that put
// spaces between their words, and on every page that has them. Loads each language's index from the build and searches it with the module the search box runs
// (.vitepress/theme/minisearch.ts) and VitePress's own options, then checks that the box in the build has that module and that nothing in the
// site's data needs `new Function`, which the docs' Content-Security-Policy refuses.
//   node scripts/check-search.ts            the words themselves (search-words.ts): part of `pnpm run check`
//   node scripts/check-search.ts <dist>     the build: part of `pnpm run check:dist`; also prints the size of each index
import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { gzipSync } from 'node:zlib'
import { DOCS_LOCALES } from '../.vitepress/locales.gen.mts'
import { hasRun, indexWords, queryWords } from '../.vitepress/search-words.ts'

const problems: string[] = []

/** [text, the words of the index, the words of a query]. */
const WORDS: [string, string, string][] = [
  ['安装令牌', '安装 装令 令牌 牌', '安装 装令 令牌'],
  ['一次性安装令牌。', '一次 次性 性安 安装 装令 令牌 牌', '一次 次性 性安 安装 装令 令牌'],
  ['DNS服务器', 'DNS 服务 务器 器', 'DNS 服务 务器'],
  ['用 IPv6测速', '用 IPv6 测速 速', '用 IPv6 测速'],
  ['牌', '牌', '牌'],
  ['インストール用トークン', 'イン ンス スト トー ール ル用 用ト トー ーク クン ン', 'イン ンス スト トー ール ル用 用ト トー ーク クン'],
  ['使い方・設定', '使い い方 方 設定 定', '使い い方 設定'],
  ['install token, node-7', 'install token node 7', 'install token node 7'],
  ['설치 토큰', '설치 토큰', '설치 토큰'],
  ['Токен установки', 'Токен установки', 'Токен установки'],
]
for (const [text, index, query] of WORDS) {
  const words = (list: string[]) => list.filter(Boolean).join(' ')
  if (words(indexWords(text)) !== index) problems.push(`${text}: the index's words are ${words(indexWords(text))}, want ${index}`)
  if (words(queryWords(text)) !== query) problems.push(`${text}: the query's words are ${words(queryWords(text))}, want ${query}`)
}

/**
 * What must be found, by language: [what is typed, the page that must be among the first results]. The site's words for the token, the credits and
 * the traffic, and an everyday word or two.
 */
const FOUND: Record<string, [string, string][]> = {
  en: [['install token', 'nodes/install'], ['uninstall', 'nodes/install'], ['credits', 'nodes/rules'], ['traffic', 'nodes/rules'], ['docker', 'nodes/install']],
  'zh-CN': [['安装令牌', 'nodes/install'], ['令牌', 'nodes/install'], ['积分', 'nodes/rules'], ['流量', 'nodes/rules'], ['卸载', 'nodes/install'], ['怎么卸载节点', 'nodes/install'],
    ['额度', 'guide/limits'], ['docker 卸载', 'nodes/install'], ['申请不被测', 'webmasters']],
  'zh-TW': [['安裝權杖', 'nodes/install'], ['權杖', 'nodes/install'], ['積分', 'nodes/rules'], ['流量', 'nodes/rules'], ['額度', 'guide/limits']],
  ja: [['インストール用トークン', 'nodes/install'], ['トークン', 'nodes/install'], ['クレジット', 'nodes/rules'], ['通信量', 'nodes/rules'], ['アンインストール', 'nodes/install'], ['利用枠', 'guide/limits']],
  ko: [['설치 토큰', 'nodes/install'], ['크레딧', 'nodes/rules']],
  es: [['token de instalación', 'nodes/install'], ['créditos', 'nodes/rules']],
  ru: [['токен установки', 'nodes/install'], ['кредиты', 'nodes/rules']],
  'pt-BR': [['token de instalação', 'nodes/install'], ['créditos', 'nodes/rules']],
}
/** The pages of a language whose text has the words, by their address: what a search for them must find, wherever they stand in a clause. */
function pagesWith(typed: string, dir: string, pages: readonly string[]): string[] {
  return pages.filter((f) => {
    const html = readFileSync(join(dist!, dir, f), 'utf8')
    const from = html.indexOf('<main')
    const text = html.slice(from, html.indexOf('</main>', from)).replace(/<[^>]*>/g, '')
    return from >= 0 && text.includes(typed)
  }).map((f) => `/docs/${dir}${f.replace(/(^|\/)index\.html$/, '$1').replace(/\.html$/, '')}`)
}
/** How far down the list the page may be: a reader sees about this many results without scrolling. */
const FIRST = 5
/** The most an index may weigh compressed: it is fetched when the search is first opened. */
const MAX_GZIP_KB = 90

const dist = process.argv[2]
if (process.argv.length > 3) {
  console.error('usage: check-search.ts [<dist>]')
  process.exit(2)
}
if (dist) {
  const chunks = join(resolve(dist), 'assets', 'chunks')
  if (!existsSync(chunks)) {
    console.error(`check-search: ${chunks} is missing, build first`)
    process.exit(1)
  }
  const names = readdirSync(chunks)
  const { default: search } = await import('../.vitepress/theme/minisearch.ts')
  for (const l of DOCS_LOCALES) {
    const file = names.find((n) => n.startsWith(`@localSearchIndex${l.path || 'root'}.`) && n.endsWith('.js'))
    if (!file) {
      problems.push(`${l.tag}: no search index in ${chunks}`)
      continue
    }
    const { default: json } = await import(pathToFileURL(join(chunks, file)).href) as { default: string }
    // The options of VitePress's box (VPLocalSearchBox.vue).
    const index = search.loadJSON(json, { fields: ['title', 'titles', 'text'], storeFields: ['title', 'titles'], searchOptions: { fuzzy: 0.2, prefix: true, boost: { title: 4, text: 2, titles: 1 } } })
    const cases = FOUND[l.tag]
    if (!cases) problems.push(`${l.tag}: check-search.ts has no words to look for in this language`)
    const dir = l.path ? `${l.path}/` : ''
    const pages = (readdirSync(join(dist, dir), { recursive: true }) as string[]).filter((f) => f.endsWith('.html') && f !== 'index.html' && f !== '404.html' && (l.path || !DOCS_LOCALES.some((o) => o.path && f.startsWith(`${o.path}/`))))
    for (const [typed, page] of cases ?? []) {
      const all = index.search(typed).map((r) => String(r.id))
      const got = all.slice(0, FIRST)
      if (!got.some((id) => id.split('#')[0] === `/docs/${dir}${page}`)) problems.push(`${l.tag}: "${typed}" does not find ${page} among the first ${FIRST}: ${got.join(', ') || 'nothing found'}`)
      const found = new Set(all.map((id) => id.split('#')[0]))
      // The list of the API reference is in the index by its title alone (config.mts): what it lists stands on the pages it leads to.
      const missed = hasRun(typed) ? pagesWith(typed, dir, pages).filter((p) => !found.has(p) && !p.endsWith('/api/reference')) : []
      if (missed.length) problems.push(`${l.tag}: "${typed}" is on ${missed.join(', ')} too, which the search does not find`)
    }
    const kb = gzipSync(readFileSync(join(chunks, file)), { level: 9 }).length / 1024
    if (kb > MAX_GZIP_KB) problems.push(`${l.tag}: the index is ${kb.toFixed(1)} KB compressed, more than ${MAX_GZIP_KB}`)
    console.log(`check-search: ${l.tag}: ${index.documentCount} sections, ${index.termCount} words, ${(json.length / 1024).toFixed(0)} KB, ${kb.toFixed(1)} KB compressed`)
  }
  const box = names.filter((n) => n.startsWith('VPLocalSearchBox.') && n.endsWith('.js'))
  if (box.length !== 1 || !readFileSync(join(chunks, box[0]!), 'utf8').includes('Script=Hiragana')) {
    problems.push('the search box of the build does not have the words of search-words.ts (config.mts, cmt-search-words): did VitePress rename or rewrite VPLocalSearchBox.vue?')
  }
  for (const n of names.filter((x) => x.endsWith('.js'))) {
    if (readFileSync(join(chunks, n), 'utf8').includes('_vp-fn_')) problems.push(`${n}: a function in the theme's configuration, which the browser would have to make with new Function: the docs' Content-Security-Policy refuses that`)
  }
}
if (problems.length) {
  for (const p of problems) console.error(`check-search: ${p}`)
  process.exit(1)
}
console.log(`check-search: ok (${WORDS.length} texts${dist ? `, the words of ${Object.keys(FOUND).length} languages found in the build` : ''})`)

import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { defineConfigWithTheme, type DefaultTheme, type HeadConfig, type LocaleConfig } from 'vitepress'
import { DEFAULT_TAG, DOCS_LOCALES, DRAFT_DOCS_PATHS, type DocsLocale } from './locales.gen.mts'
import { selectOpenSource } from './open-source-blocks.mts'
import { jaGlue, jaGlueTokens, jaMarkCell, jaPhrases } from './ja-phrases.mts'
import { OPEN_SOURCE } from './open-source.mts'
import { sections } from './pages.mts'
import DOCS_WORDS from './docs-words.json' with { type: 'json' }
import { SITE_WORDS, type SiteWords } from './site.gen.mts'

// The languages are the registry's (locales.gen.mts, generated from ui/i18n by pnpm gen:locales): English, the default,
// at the root of /docs/, every other language under its own prefix (/docs/zh-cn/, /docs/zh-tw/).
const SITE = 'https://www.cloud.me'
const BASE = '/docs/'

/**
 * The docs' own words in each language (docs-words.json): each docs language's title and description, the sidebar's group and
 * page labels (pages.mts has the groups and pages themselves), and VitePress's labels, search words and hard-coded names that the
 * site has no words for. zh-CN and en are written for the docs, ja, ko, es, ru and pt-BR
 * translated, and zh-TW generated from zh-CN by scripts/zhtw.ts as the docs' zh-tw pages are (OpenCC s2twp, the shared glossary,
 * scripts/zh-tw-docs.json; zhtw.ts --check fails when it is out of date). The site's words where it has them come from ui/locales through
 * site.gen.mts (its ui: the main navigation's name, the menu, the skip link, the language menu, the theme, the pager, the 404 page;
 * gen-site.ts --check keeps them in step). The names VitePress hard-codes go to the client as themeConfig.navNames and the theme sets them
 * (theme/index.ts).
 */
interface DocsWords {
  title: string; description: string; outline: string; prev: string; next: string; search: string; searchName: string
  /** The sidebar's labels (pages.mts has its groups and pages): the groups by id, the pages by path. */
  sidebar: { sections: Readonly<Record<string, string>>; pages: Readonly<Record<string, string>> }
  /** Hard-coded accessible names the site has no words for: the "…" button's, the phone menu button's, the sidebar's. */
  nav: { extra: string; mobile: string; sidebar: string }
  toTop: string; toLight: string; toDark: string; docsHome: string
  modal: {
    displayDetails: string; resetButtonTitle: string; backButtonTitle: string; noResultsText: string
    footer: { selectText: string; selectKeyAriaLabel: string; navigateText: string; navigateUpKeyAriaLabel: string; navigateDownKeyAriaLabel: string
      closeText: string; closeKeyAriaLabel: string }
  }
}
const words = DOCS_WORDS as unknown as Readonly<Record<string, DocsWords>>

/** The footer's words in a language (SiteFooter.vue), Japanese with its break places marked (U+200B, breakable). */
export type SiteFooterWords = Pick<SiteWords, 'name' | 'home' | 'tagline' | 'copyright' | 'groups' | 'legal'>
/** The docs' theme config: VitePress's, the accessible names it hard-codes, in the page's language (theme/index.ts), and the footer's words. */
export interface DocsThemeConfig extends DefaultTheme.Config { navNames?: { main: string; pager: string } & DocsWords['nav']; siteFooter?: SiteFooterWords }

/** A text with its break places marked by U+200B in Japanese (jaPhrases), as it is in other languages; SiteFooter.vue renders them as <wbr>. */
const breakable = (l: DocsLocale, t: string): string => (l.tag === 'ja' ? jaPhrases(jaGlue(t)).join('\u200b') : t)
const html = (t: string): string => t.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
/**
 * A text for the places where VitePress sets it with v-html (the title, the sidebar's labels and the pager's links, which are the same
 * labels): with a <wbr> where Japanese may break (jaPhrases), and no other markup in it.
 */
const markup = (l: DocsLocale, t: string): string => (l.tag === 'ja' ? jaPhrases(jaGlue(t)) : [t]).map(html).join('<wbr>')

const rootLocale = DOCS_LOCALES.find((l) => l.path === '')
if (!rootLocale || rootLocale.tag !== DEFAULT_TAG) throw new Error(`locales.gen.mts: the docs root must be the default language ${DEFAULT_TAG}`)

// A language's own prefix inside the site: '' for the root, 'zh-cn/' for the others.
const dirOf = (l: DocsLocale): string => (l.path ? `${l.path}/` : '')

/** A label of the sidebar in a language (docs-words.json): a group's by its id, a page's by its path. */
function label(l: DocsLocale, kind: keyof DocsWords['sidebar'], key: string): string {
  const t = words[l.tag]?.sidebar?.[kind]?.[key]
  if (!t) throw new Error(`.vitepress/docs-words.json: no ${l.tag} sidebar ${kind === 'sections' ? 'group' : 'page'} label for ${key}`)
  return t
}

/** A link to the site in the header: the same tab and no arrow (VitePress opens a https:// link in a new tab with an arrow by default). */
const SAME_TAB = { target: '_self', noIcon: true } as const

function theme(l: DocsLocale): DocsThemeConfig {
  const w = words[l.tag]; if (!w) throw new Error(`.vitepress/docs-words.json: the registry gives ${l.tag} documentation but it has no words for it`)
  const s = SITE_WORDS[l.tag]; if (!s) throw new Error(`.vitepress/site.gen.mts: no words for ${l.tag} (run node scripts/gen-site.ts)`)
  const b = (t: string): string => breakable(l, t)
  return {
    // The site's icon, its header links in this language, then the API reference and the docs' home.
    logo: '/logo.svg',
    // The title as VitePress shows it (v-html), with <wbr> where Japanese may break (jaPhrases).
    siteTitle: markup(l, w.title),
    // The site's header: the test tools in one menu, the node map, the API reference, the docs' home. The links to the site
    // open in the same tab with no external-link arrow, as the footer's and the site's own header do.
    nav: [
      { text: s.tools.text, items: s.tools.items.map((n) => ({ text: n.text, link: n.href, ...SAME_TAB })) },
      { text: s.nodes.text, link: s.nodes.href, ...SAME_TAB }, { text: s.api.text, link: s.api.href }, { text: s.docs.text, link: s.docs.href },
    ],
    // The labels are v-html too (the sidebar's and the pager's): Japanese with its break places, as the title.
    sidebar: sections.map((sec) => ({
      text: markup(l, label(l, 'sections', sec.id)),
      items: sec.pages.map((p) => ({ text: markup(l, label(l, 'pages', p)), link: `/${dirOf(l)}${p}` })),
    })),
    outline: { label: w.outline },
    docFooter: { prev: w.prev, next: w.next },
    sidebarMenuLabel: s.ui.menu, returnToTopLabel: w.toTop, darkModeSwitchLabel: s.ui.theme, lightModeSwitchTitle: w.toLight,
    darkModeSwitchTitle: w.toDark, langMenuLabel: s.ui.langMenu, skipToContentLabel: s.ui.skip, navNames: { main: s.ui.mainNav, pager: s.ui.pager, ...w.nav },
    // The 404 page (VitePress's NotFound): the site's title and text, the link back to the docs' home in this language.
    notFound: { title: s.ui.notFound, quote: s.ui.notFoundBody, linkText: w.docsHome, linkLabel: w.docsHome },
    // The footer's words (SiteFooter.vue), Japanese with its break places.
    siteFooter: {
      name: s.name, home: s.home, tagline: b(s.tagline), copyright: b(s.copyright),
      groups: s.groups.map((g) => ({ title: b(g.title), links: g.links.map((k) => ({ ...k, text: b(k.text) })) })),
      legal: s.legal.map((k) => ({ ...k, text: b(k.text) })),
    },
  }
}

const locales: LocaleConfig<DocsThemeConfig> = {}
for (const l of DOCS_LOCALES) {
  const w = words[l.tag]
  if (!w) throw new Error(`.vitepress/docs-words.json: the registry gives ${l.tag} documentation but it has no words for it`)
  locales[l.path || 'root'] = {
    label: l.native, lang: l.tag, dir: l.dir, ...(l.path ? { link: `/${l.path}/` } : {}),
    title: w.title, description: w.description, themeConfig: theme(l),
  }
}

// Pages are keyed by their clean URL below /docs/: '' (index.md), 'guide/' (guide/index.md), 'zh-cn/guide/tools'.
const keyOf = (page: string): string => page.replace(/(^|\/)index\.md$/, '$1').replace(/\.md$/, '')

function split(key: string): [DocsLocale, string] {
  const first = key.split('/')[0]
  const l = DOCS_LOCALES.find((d) => d.path !== '' && d.path === first)
  return l ? [l, key.slice(dirOf(l).length)] : [rootLocale!, key]
}

const href = (l: DocsLocale, rest: string): string => `${SITE}${BASE}${dirOf(l)}${rest}`

// The language versions of a page (every docs language that has it) and x-default, the English page: the same
// list in each page's head and in the sitemap.
function alternates(key: string, keys: ReadonlySet<string>): { hreflang: string; href: string }[] {
  const [, rest] = split(key)
  const out = DOCS_LOCALES.filter((l) => keys.has(dirOf(l) + rest)).map((l) => ({ hreflang: l.hreflang, href: href(l, rest) }))
  if (keys.has(rest)) out.push({ hreflang: 'x-default', href: href(rootLocale!, rest) })
  return out
}

// Published under https://www.cloud.me/docs/ by the site's edge (OpenResty).
// The documentation may be indexed, so no noindex here.
export default defineConfigWithTheme<DocsThemeConfig>({
  base: BASE,
  cleanUrls: true,
  // A draft language's pages (written before it is published) stay out of the build until the registry publishes it.
  srcExclude: ['README.md', 'scripts/**', ...DRAFT_DOCS_PATHS.map((p) => `${p}/**`)],
  // The edge serves the docs with script-src 'self' plus the hashes of the inline scripts:
  // site data and the hash map go to a JS chunk instead of an inline <script>, so the pages keep as few inline scripts
  // as VitePress allows (the two of the default theme). A VitePress upgrade must not change them unnoticed: the build
  // check of the private repository compares them with the edge's list.
  metaChunk: true,
  head: [['meta', { name: 'theme-color', content: '#2370cd' }]],
  // The home page's texts are set with v-html too (VPHero: the title's two parts and the line under it; VPFeature: each card's title and text),
  // so the Japanese ones get their break places here, at the page's data, as the title, the sidebar and the pager get theirs: with <wbr> where
  // jaPhrases says, and no other markup in them. The page's source (ja/index.md) stays plain text; theme/custom.css keeps Japanese and Korean whole
  // there (word-break: keep-all, line-break: strict), so that every engine breaks them alike. The hero's buttons are text, no wrapping (nowrap).
  transformPageData(pageData) {
    const fm = pageData.frontmatter as { layout?: string; hero?: Record<string, unknown>; features?: Record<string, unknown>[] }
    if (fm.layout !== 'home') return undefined
    const [l] = split(keyOf(pageData.relativePath))
    if (l.tag !== 'ja') return undefined
    const mark = <T extends Record<string, unknown>>(o: T, keys: readonly string[]): T =>
      ({ ...o, ...Object.fromEntries(keys.filter((k) => typeof o[k] === 'string').map((k) => [k, markup(l, o[k] as string)])) })
    return {
      frontmatter: {
        ...fm,
        ...(fm.hero ? { hero: mark(fm.hero, ['name', 'text', 'tagline']) } : {}),
        ...(fm.features ? { features: fm.features.map((f) => mark(f, ['title', 'details'])) } : {}),
      },
    }
  },
  // Each page names itself (canonical) and its language versions (hreflang, x-default = English) with absolute URLs;
  // only <link> tags, so the edge's script-src stays as it is. Not for the 404 page.
  transformHead({ page, pageData, siteConfig }): HeadConfig[] {
    if (pageData.isNotFound) return []
    const key = keyOf(page)
    const [l, rest] = split(key)
    const keys = new Set(siteConfig.pages.map(keyOf))
    return [
      ['link', { rel: 'canonical', href: href(l, rest) }],
      ...alternates(key, keys).map((a): HeadConfig => ['link', { rel: 'alternate', hreflang: a.hreflang, href: a.href }]),
    ]
  },
  // /docs/sitemap.xml: one <url> per page and language. VitePress groups the languages itself, but with each locale's
  // lang (zh-CN) and without x-default; the links are replaced with the same alternates as the pages' heads.
  sitemap: {
    hostname: `${SITE}${BASE}`,
    transformItems(items) {
      const keys = new Set(items.map((i) => i.url))
      return items.map((i) => ({ ...i, links: alternates(i.url, keys).map((a) => ({ lang: a.hreflang, url: a.href })) }))
    },
  },
  // The <!-- open-source: on|off --> blocks of a page follow the switch of open-source.mts. Applied to the
  // source before markdown-it parses it, so the pages, their page data and the local search index (VitePress renders
  // the pages for it with this same markdown-it instance) never contain the other state's text.
  markdown: {
    config(md) {
      md.core.ruler.after('normalize', 'cmt_open_source', (state) => {
        state.src = selectOpenSource(state.src, OPEN_SOURCE, String(state.env?.relativePath ?? 'page'))
      })
      // The Japanese pages' running text: a Latin word or a number, a space and a particle become one no-break stretch (jaGlue), so that no line starts
      // with the particle ("IP / のいずれか"). The last core rule, after the anchors and the headers are made: the headings' ids, the outline and the links to them keep
      // the plain space (and the sources stay as they are). The text of the page's inline tokens only; a code and a fence are not touched.
      // And in the first cell of a table's row, its label, the break places of jaPhrases (<wbr>, jaMarkCell), so that a word is not broken in the middle in a narrow column; custom.css keeps
      // those cells whole. The other cells are sentences and numbers: kept whole they made the tables scroll sideways on a phone, so they wrap as the paragraphs do.
      md.core.ruler.push('cmt_ja_glue', (state) => {
        if (!String(state.env?.relativePath ?? '').startsWith('ja/')) return
        const make = (type: string, content: string) => Object.assign(new state.Token(type, '', 0), { content })
        let cell = -1 // the cell being read: its place in its row, -1 outside a cell
        let next = 0
        for (const token of state.tokens) {
          if (token.type === 'tr_open') next = 0
          else if (token.type === 'th_open' || token.type === 'td_open') cell = next++
          else if (token.type === 'th_close' || token.type === 'td_close') cell = -1
          else if (token.type === 'inline' && token.children) {
            jaGlueTokens(token.children)
            if (cell === 0) token.children = jaMarkCell(token.children, make)
          }
        }
      })
    },
  },
  // public/.well-known/security.txt points at this site's policy page (/docs/security); once the agent is open
  // source its Policy is the repository's SECURITY.md.
  buildEnd(site) {
    if (!OPEN_SOURCE) return
    const file = join(site.outDir, '.well-known/security.txt')
    const txt = readFileSync(file, 'utf8')
    const next = txt.replace(/^Policy: .*$/m, 'Policy: https://github.com/cloudme-test/agent/blob/main/SECURITY.md')
    if (next === txt) throw new Error(`${file}: no Policy line to point at the repository`)
    writeFileSync(file, next)
  },
  locales,
  // The local search in each docs language (its keys are the locales' keys: 'root' for English). The button's name is its aria-label:
  // from 768 to 1279 px the button is only its icon (custom.css); the dialog's words are ui's.
  themeConfig: {
    search: {
      provider: 'local',
      options: {
        locales: Object.fromEntries(DOCS_LOCALES.map((l) => {
          const w = words[l.tag]!
          return [l.path || 'root', { translations: { button: { buttonText: w.search, buttonAriaLabel: w.searchName }, modal: w.modal } }]
        })),
      },
    },
  },
})

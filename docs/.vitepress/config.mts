import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfigWithTheme, type DefaultTheme, type HeadConfig, type LocaleConfig } from 'vitepress'
import { DEFAULT_TAG, DOCS_LOCALES, DRAFT_DOCS_PATHS, type DocsLocale } from './locales.gen.mts'
import { CLOSED_PAGES } from './switches.mts'
import { selectOpenSource } from './open-source-blocks.mts'
import { jaGlue, jaGlueTokens, jaMarkCell, jaPhrases } from './ja-phrases.mts'
import { llmsTxt, markdownOf, plainPage } from './markdown-pages.mts'
import { OPEN_SOURCE } from './open-source.mts'
import { OLD_IDS } from './old-ids.mts'
import { sections } from './pages.mts'
import { searchWords } from './search-words.ts'
import DOCS_WORDS from './docs-words.json' with { type: 'json' }
import { SITE_WORDS, type SiteWords } from './site.gen.mts'
import { THEME_BOOT } from './theme-boot.gen.mts'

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
  sidebar: { sections: Readonly<Record<string, string>>; pages: Readonly<Record<string, string>>; about: Readonly<Record<string, string>> }
  /** Hard-coded accessible names the site has no words for: the "…" button's, the phone menu button's, the sidebar's. */
  nav: { extra: string; mobile: string; sidebar: string }
  toTop: string; docsHome: string
  /** The copy button of a code block: its name, and the word beside it once the code is copied. */
  copy: { name: string; done: string }
  modal: {
    displayDetails: string; resetButtonTitle: string; backButtonTitle: string; noResultsText: string
    footer: { selectText: string; selectKeyAriaLabel: string; navigateText: string; navigateUpKeyAriaLabel: string; navigateDownKeyAriaLabel: string
      closeText: string; closeKeyAriaLabel: string }
  }
}
const words = DOCS_WORDS as unknown as Readonly<Record<string, DocsWords>>

/** The footer's words in a language (SiteFooter.vue), Japanese with its break places marked (U+200B, breakable). */
export type SiteFooterWords = Pick<SiteWords, 'name' | 'home' | 'tagline' | 'copyright' | 'groups' | 'legal'> & { repo?: string }
/** The docs' theme config: VitePress's, the accessible names it hard-codes, in the page's language (theme/index.ts), the footer's words, and
 * those of the theme's switch (theme/ThemeChoice.vue). */
export interface DocsThemeConfig extends DefaultTheme.Config { themeNames?: { label: string; auto: string; 'b-light': string; 'b-dark': string }; navNames?: { main: string; pager: string } & DocsWords['nav']; siteFooter?: SiteFooterWords }

/** A text with its break places marked by U+200B in Japanese (jaPhrases), as it is in other languages; SiteFooter.vue renders them as <wbr>. */
const breakable = (l: DocsLocale, t: string): string => (l.tag === 'ja' ? jaPhrases(jaGlue(t)).join('\u200b') : t)
const html = (t: string): string => t.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
const attr = (t: string): string => html(t).replace(/"/g, '&quot;')
/**
 * A text for the places where VitePress sets it with v-html (the title, the sidebar's labels and the pager's links, which are the same
 * labels): with a <wbr> where Japanese may break (jaPhrases), and no other markup in it.
 */
const markup = (l: DocsLocale, t: string): string => (l.tag === 'ja' ? jaPhrases(jaGlue(t)) : [t]).map(html).join('<wbr>')

const rootLocale = DOCS_LOCALES.find((l) => l.path === '')
if (!rootLocale || rootLocale.tag !== DEFAULT_TAG) throw new Error(`locales.gen.mts: the docs root must be the default language ${DEFAULT_TAG}`)

// A language's own prefix inside the site: '' for the root, 'zh-cn/' for the others.
const dirOf = (l: DocsLocale): string => (l.path ? `${l.path}/` : '')

/** A label of the sidebar in a language (docs-words.json): a group's by its id, a page's by its path; and the line about a page. */
function label(l: DocsLocale, kind: keyof DocsWords['sidebar'], key: string): string {
  const t = words[l.tag]?.sidebar?.[kind]?.[key]
  if (!t) throw new Error(`.vitepress/docs-words.json: no ${l.tag} sidebar ${kind === 'sections' ? 'group' : 'page'} label for ${key}`)
  return t
}

/** A link to the site in the header: the same tab and no arrow (VitePress opens a https:// link in a new tab with an arrow by default). */
const SAME_TAB = { target: '_self', noIcon: true } as const

/**
 * The GitHub mark for the header's link to the source. As an SVG and not by its name: VitePress fetches a named icon from another site when its
 * style sheet of icons is missing, which the docs' Content-Security-Policy refuses.
 */
const GITHUB_MARK = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12"/></svg>'

function theme(l: DocsLocale): DocsThemeConfig {
  const w = words[l.tag]; if (!w) throw new Error(`.vitepress/docs-words.json: the registry gives ${l.tag} documentation but it has no words for it`)
  const s = SITE_WORDS[l.tag]; if (!s) throw new Error(`.vitepress/site.gen.mts: no words for ${l.tag} (run node scripts/gen-site.ts)`)
  const b = (t: string): string => breakable(l, t)
  return {
    // The site's icon, its header links in this language, then the API reference and the docs' home.
    // The site's own mark, in each theme's blue (the tile, logo.svg, is the browser tab's).
    logo: { light: '/mark-light.svg', dark: '/mark-dark.svg' },
    // The title as VitePress shows it (v-html), with <wbr> where Japanese may break (jaPhrases).
    siteTitle: markup(l, w.title),
    // The site's header: the test tools in one menu, the node map, the API and the docs in the developers' menu, and the member's own pages: a plain
    // link, the docs do not know who is signed in. The links to the site open in the same tab with no external-link arrow, as the
    // footer's and the site's own header do.
    nav: [
      { text: s.tools.text, items: s.tools.items.map((n) => ({ text: n.text, link: n.href, ...SAME_TAB })) },
      { text: s.nodes.text, link: s.nodes.href, ...SAME_TAB },
      { text: s.developers.text, items: s.developers.items.map((n) => ({ text: n.text, link: n.href })) },
      { text: s.account.text, link: s.account.href, ...SAME_TAB },
    ],
    // The source of the node software: the mark in the header from 1280 px, in the "…" menu below that and in the phone's menu.
    ...(OPEN_SOURCE ? { socialLinks: [{ icon: { svg: GITHUB_MARK }, link: s.repo, ariaLabel: 'GitHub' }] } : {}),
    // The labels are v-html too (the sidebar's and the pager's): Japanese with its break places, as the title.
    sidebar: sections.map((sec) => ({
      text: markup(l, label(l, 'sections', sec.id)),
      items: sec.pages.map((p) => ({ text: markup(l, label(l, 'pages', p)), link: `/${dirOf(l)}${p}` })),
    })),
    // The contents list has the parts of a section too: the packages, Docker Compose and the two ways with Podman are parts.
    outline: { label: w.outline, level: [2, 3] },
    docFooter: { prev: w.prev, next: w.next },
    sidebarMenuLabel: s.ui.menu, returnToTopLabel: w.toTop, darkModeSwitchLabel: s.ui.theme,
    themeNames: { label: s.ui.theme, auto: s.ui.themeAuto, 'b-light': s.ui.themeLight, 'b-dark': s.ui.themeDark }, langMenuLabel: s.ui.langMenu, skipToContentLabel: s.ui.skip, navNames: { main: s.ui.mainNav, pager: s.ui.pager, ...w.nav },
    // The 404 page (VitePress's NotFound): the site's title and text, the link back to the docs' home in this language.
    notFound: { title: s.ui.notFound, quote: s.ui.notFoundBody, linkText: w.docsHome, linkLabel: w.docsHome },
    // The footer's words (SiteFooter.vue), Japanese with its break places.
    siteFooter: {
      name: s.name, home: s.home, tagline: b(s.tagline), copyright: b(s.copyright),
      groups: s.groups.map((g) => ({ title: b(g.title), links: g.links.map((k) => ({ ...k, text: b(k.text) })) })),
      legal: s.legal.map((k) => ({ ...k, text: b(k.text) })),
      ...(OPEN_SOURCE ? { repo: s.repo } : {}),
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

/** What a page answers, for search engines and previews: its name and the line about it; the docs' own description on their home page. */
function descriptionOf(l: DocsLocale, rest: string): string {
  if (rest === '') return words[l.tag]!.description
  return `${label(l, 'pages', rest)}${/^(zh|ja)/.test(l.tag) ? '：' : ': '}${label(l, 'about', rest)}`
}

// Pages are keyed by their clean URL below /docs/: '' (index.md), 'guide/' (guide/index.md), 'zh-cn/guide/tools'.
const keyOf = (page: string): string => page.replace(/(^|\/)index\.md$/, '$1').replace(/\.md$/, '')

function split(key: string): [DocsLocale, string] {
  const first = key.split('/')[0]
  const l = DOCS_LOCALES.find((d) => d.path !== '' && d.path === first)
  return l ? [l, key.slice(dirOf(l).length)] : [rootLocale!, key]
}

const href = (l: DocsLocale, rest: string): string => `${SITE}${BASE}${dirOf(l)}${rest}`

/** Where a page stands in the docs, for a search engine's line above a result: their home page, the API's for a page of the API, the page itself. */
function breadcrumb(l: DocsLocale, rest: string, keys: ReadonlySet<string>): HeadConfig[] {
  if (rest === '') return []
  const path = ['', ...(rest.startsWith('api/') && rest !== 'api/' && keys.has(`${dirOf(l)}api/`) ? ['api/'] : []), rest]
  const data = {
    '@context': 'https://schema.org', '@type': 'BreadcrumbList',
    itemListElement: path.map((p, i) => ({ '@type': 'ListItem', position: i + 1, name: p === '' ? words[l.tag]!.title : label(l, 'pages', p), item: href(l, p) })),
  }
  return [['script', { type: 'application/ld+json' }, JSON.stringify(data).replace(/</g, '\\u003c')]]
}

// The language versions of a page (every docs language that has it) and x-default, the English page: the same
// list in each page's head and in the sitemap.
function alternates(key: string, keys: ReadonlySet<string>): { hreflang: string; href: string }[] {
  const [, rest] = split(key)
  const out = DOCS_LOCALES.filter((l) => keys.has(dirOf(l) + rest)).map((l) => ({ hreflang: l.hreflang, href: href(l, rest) }))
  if (keys.has(rest)) out.push({ hreflang: 'x-default', href: href(rootLocale!, rest) })
  return out
}

/** The pages of the API reference: the list and one for each group of operations (scripts/gen-api.mjs). */
const REFERENCE = /(^|\/)api\/(reference|tests|nodes|monitors|account|community)\.md$/
/** A reference page's title, its operations' headings and the line with the path under each; of the list the title alone, the rest is on the pages. */
const operationsOf = (src: string): string => src.split(/^## .*\{#objects\}$/m)[0]!.split('\n').filter((l, i, all) => /^# |^`[A-Z]+ \/api\//.test(l) || (l.startsWith('## ') && /^`[A-Z]+ \/api\//.test(all[i + 2] ?? ''))).join('\n\n')

/** A block of code, indented in a list or not, with its fence of backticks (\x60: the checks that read this file take a bare one for a string's). */
const CODE = /^( *)(\x60{3,}).*\n(?:.*\n)*?\1\2 *$/gm
/**
 * What the search's index has of a page: its text without the blocks of code, which are copied and not searched for (a name that matters stands in the text
 * too); of the reference's pages the operations: their names, paths and permissions, not the hundreds of fields, whose text is the specification's English on
 * every language's page.
 */
const searched = (src: string, page: string): string => (REFERENCE.test(page) ? operationsOf(src) : src).replace(CODE, '')

// Published under https://www.cloud.me/docs/ by the site's edge (OpenResty).
// The documentation may be indexed, so no noindex here.
export default defineConfigWithTheme<DocsThemeConfig>({
  base: BASE,
  cleanUrls: true,
  // A draft language's pages (written before it is published) stay out of the build until the registry publishes it.
  // So do the pages about what is not open to everybody yet (switches.mts).
  srcExclude: ['README.md', 'scripts/**', ...DRAFT_DOCS_PATHS.map((p) => `${p}/**`), ...CLOSED_PAGES.map((p) => `**/${p}.md`)],
  // The edge serves the docs with script-src 'self' plus the hashes of the inline scripts:
  // site data and the hash map go to a JS chunk instead of an inline <script>, so the pages keep as few inline scripts
  // as VitePress allows (the two of the default theme) and the site's start script for the theme (transformHead). A VitePress upgrade must not change them unnoticed: the build
  // check of the private repository compares them with the edge's list.
  metaChunk: true,
  // The theme is the site's (theme/theme-choice.ts). VitePress keeps a choice of its own beside it, under a key of its own, and has no setting to leave
  // only that out: without `appearance` its places for a switch go too. So it is told to keep nothing and to change no element (no page has this id),
  // and its switch is replaced by the site's three-way one (vite.plugins below). Its script in the head stays, ahead of the site's, which has the last word.
  appearance: { storageKey: null, selector: '#no-such-element' },
  // The colour of the browser's own bar: the page's ground in the light theme; theme/theme-choice.ts keeps it the one of the theme in force.
  head: [['meta', { name: 'theme-color', content: '#ffffff' }]],
  // VitePress fetches every page that is linked from the part of the page in view, the same page in the seven other languages with it, and the edge's
  // front refuses such guesses (503), a dozen a page. A page is small and comes when it is asked for.
  router: { prefetchLinks: false },
  // The home page's texts are set with v-html too (VPHero: the title's two parts and the line under it; VPFeature: each card's title and text),
  // so the Japanese ones get their break places here, at the page's data, as the title, the sidebar and the pager get theirs: with <wbr> where
  // jaPhrases says, and no other markup in them. The page's source (ja/index.md) stays plain text; theme/custom.css keeps Japanese and Korean whole
  // there (word-break: keep-all, line-break: strict), so that every engine breaks them alike. The hero's buttons are text, no wrapping (nowrap).
  // And each page has a description of its own.
  transformPageData(pageData) {
    const fm = pageData.frontmatter as { layout?: string; hero?: Record<string, unknown>; features?: Record<string, unknown>[] }
    if (pageData.isNotFound) return undefined
    const [l, rest] = split(keyOf(pageData.relativePath))
    const description = descriptionOf(l, rest)
    if (fm.layout !== 'home' || l.tag !== 'ja') return { description }
    const mark = <T extends Record<string, unknown>>(o: T, keys: readonly string[]): T =>
      ({ ...o, ...Object.fromEntries(keys.filter((k) => typeof o[k] === 'string').map((k) => [k, markup(l, o[k] as string)])) })
    return {
      description,
      frontmatter: {
        ...fm,
        ...(fm.hero ? { hero: mark(fm.hero, ['name', 'text', 'tagline']) } : {}),
        ...(fm.features ? { features: fm.features.map((f) => mark(f, ['title', 'details'])) } : {}),
      },
    }
  },
  // Each page names itself (canonical) and its language versions (hreflang, x-default = English) with absolute URLs;
  // Not for the 404 page. And, on every page, the site's start script for the theme, after VitePress's own.
  // And what a link to it shows elsewhere (Open Graph): its name, its description and the site's picture in its language.
  transformHead({ page, pageData, siteConfig }): HeadConfig[] {
    const boot: HeadConfig = ['script', { id: 'cmt-theme' }, THEME_BOOT]
    if (pageData.isNotFound) return [boot]
    const key = keyOf(page)
    const [l, rest] = split(key)
    const keys = new Set(siteConfig.pages.map(keyOf))
    return [
      ['link', { rel: 'canonical', href: href(l, rest) }],
      ...alternates(key, keys).map((a): HeadConfig => ['link', { rel: 'alternate', hreflang: a.hreflang, href: a.href }]),
      ...Object.entries({
        type: 'article', site_name: words[l.tag]!.title, title: pageData.title || words[l.tag]!.title, description: descriptionOf(l, rest), url: href(l, rest),
        image: `${SITE}/og/og-${l.tag}.png`, 'image:width': '1200', 'image:height': '630',
      }).map(([k, v]): HeadConfig => ['meta', { property: `og:${k}`, content: v }]),
      ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
      ...breadcrumb(l, rest, keys),
      // The same page in Markdown, for programs that read it (buildEnd writes it).
      ['link', { rel: 'alternate', type: 'text/markdown', href: `${SITE}${BASE}${markdownOf(key)}` }],
      boot,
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
  // The search box takes MiniSearch from the theme, with the words Chinese and Japanese need (theme/minisearch.ts); the library is the same.
  // VitePress's switch of the theme is the site's three-way one, wherever VitePress has it (the header, its "…" menu, the phone's menu).
  vite: {
    plugins: [{
      name: 'cmt-search-words',
      enforce: 'pre',
      resolveId: (id: string, importer?: string) =>
        (id === 'minisearch' && /VPLocalSearchBox\.vue/.test(importer ?? '') ? fileURLToPath(new URL('./theme/minisearch.ts', import.meta.url)) : undefined),
    }, {
      name: 'cmt-theme-choice',
      enforce: 'pre',
      resolveId: (id: string) => (id.endsWith('/VPSwitchAppearance.vue') ? fileURLToPath(new URL('./theme/ThemeChoice.vue', import.meta.url)) : undefined),
    }],
  },
  // The <!-- open-source: on|off --> blocks of a page follow the switch of open-source.mts, the others those of switches.mts. Applied to the
  // source before markdown-it parses it, so the pages, their page data and the local search index (VitePress renders
  // the pages for it with this same markdown-it instance) never contain the other state's text.
  markdown: {
    // The light theme of the code blocks with enough contrast on their ground (the green of VitePress's github-light is 4.43:1 there).
    theme: { light: 'github-light-high-contrast', dark: 'github-dark' },
    config(md) {
      md.core.ruler.after('normalize', 'cmt_open_source', (state) => {
        state.src = selectOpenSource(state.src, OPEN_SOURCE, String(state.env?.relativePath ?? 'page'))
      })
      // The copy button of a code block, in the page's language (VitePress has one name for all languages): its name, and the word it shows once the code is
      // copied, which custom.css takes from the attribute.
      const fence = md.renderer.rules.fence!
      md.renderer.rules.fence = (tokens, idx, options, env, self) => {
        const [l] = split(String(env?.relativePath ?? ''))
        const { name, done } = words[l.tag]!.copy
        const html = fence(tokens, idx, options, env, self)
        const out = html.replace(/<button title="[^"]*" class="copy">/, `<button type="button" title="${attr(name)}" aria-label="${attr(name)}" data-done="${attr(done)}" class="copy">`)
        if (out === html) throw new Error(`${String(env?.relativePath)}: a code block has no copy button as config.mts knows it (did VitePress change it?)`)
        return out
      }
      // The ids a heading had before (old-ids.mts): an empty element with each, inside the heading, so that links to them still lead there. The contents list
      // and the search read the heading's text and its own id, and neither changes.
      md.core.ruler.push('cmt_old_ids', (state) => {
        const [, rest] = split(keyOf(String(state.env?.relativePath ?? '')))
        const old = OLD_IDS[rest]
        if (!old) return
        state.tokens.forEach((token, i) => {
          if (token.type !== 'heading_open') return
          const ids = old[token.attrGet('id') ?? ''] ?? []
          state.tokens[i + 1]!.children!.unshift(...ids.map((id) => Object.assign(new state.Token('html_inline', '', 0), { content: `<span id="${id}" class="cmt-old-id"></span>` })))
        })
      })
      // The sources wrap their lines, and a browser shows the end of a line in a paragraph as a space: right between two words, wrong between two Chinese or
      // Japanese characters (内核允许 容器的组), where it also cut a word in two for the search, and after a full-width stop or comma, which has its own space.
      md.core.ruler.push('cmt_cjk_wrap', (state) => {
        const stop = /[\u3000-\u303f\uff00-\uffef]/u
        const wide = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}ー\u3000-\u303f\uff00-\uffef]/u
        const joined = (before: string, after: string): boolean => stop.test(before) || (wide.test(before) && wide.test(after))
        for (const token of state.tokens) {
          if (token.type !== 'inline' || !token.children) continue
          const list = token.children
          token.children = list.filter((t, i) => t.type !== 'softbreak' || !joined([...(list[i - 1]?.content ?? '')].pop() ?? '', [...(list[i + 1]?.content ?? '')][0] ?? ''))
        }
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
  // Every page as Markdown beside it, and llms.txt (markdown-pages.mts); the edge serves llms.txt at the site's root too.
  // public/.well-known/security.txt points at this site's policy page (/docs/security); once the agent is open
  // source its Policy is the repository's SECURITY.md.
  buildEnd(site) {
    const docs = `${SITE}${BASE}`
    const pages = new Set(site.pages)
    for (const page of site.pages) {
      const file = join(site.outDir, page)
      mkdirSync(dirname(file), { recursive: true })
      writeFileSync(file, plainPage(readFileSync(join(site.srcDir, page), 'utf8'), page, { docs, pages, openSource: OPEN_SOURCE }))
    }
    writeFileSync(join(site.outDir, 'llms.txt'), llmsTxt(sections, (kind, key) => label(rootLocale!, kind, key), words[DEFAULT_TAG]!.sidebar.about, { docs, site: SITE, prefixes: DOCS_LOCALES.map((l) => l.path).filter(Boolean) }))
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
      // The index is built with the words of search-words.ts. Not enumerable, so that VitePress, which reads the option while it builds, does not write it
      // into the site's data: a function there is made with `new Function` in the browser, and the docs' policy refuses that. The search box has the same
      // words from the theme (vite.plugins above); scripts/check-search.ts fails a build where either is missing.
      // What it has of a page: searched, above.
      options: Object.defineProperties({
        locales: Object.fromEntries(DOCS_LOCALES.map((l) => {
          const w = words[l.tag]!
          return [l.path || 'root', { translations: { button: { buttonText: w.search, buttonAriaLabel: w.searchName }, modal: w.modal } }]
        })),
      }, {
        miniSearch: { value: { options: { tokenize: searchWords } }, enumerable: false },
        _render: { value: (src: string, env: { relativePath: string }, md: { render(src: string, env: object): string }) => md.render(searched(src, env.relativePath), env), enumerable: false },
      }),
    },
  },
})

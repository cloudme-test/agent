// The docs site's look and words that come from the main site (its fonts and colours, a header and
// a footer like the site's). In the private repository it reads the site's sources and writes four files:
//   .vitepress/site.gen.mts          the header's and the footer's words and links in each docs language (ui/locales/<tag>.json; the
//                                    sister site's address from web/src/bgp.ts, the support address, the node software's docs page and its
//                                    repository from web/src/content/contact.ts), the site's words for VitePress's own interface where the
//                                    site has them (its ui), and the names the pages use for the site's tools and its pages for hosts, which
//                                    check-names.ts compares with the pages
//   .vitepress/theme/brand.gen.css   VitePress's colour and font variables, and the site's spacing scale, from the site's design tokens
//                                    (ui/kit/src/styles/tokens.css)
//   .vitepress/theme-boot.gen.mts    the script in every page's head that reads the reader's theme before the page is drawn: the site's
//                                    (ui/kit/src/theme-boot.ts), and VitePress's class for the dark one
//   public/logo.svg                  the site's icon (web/public/favicon.svg)
// The public repository has none of those sources: there it only checks that the four files are there, as gen-api.mjs does.
//   node scripts/gen-site.ts          write them (pnpm run gen)
//   node scripts/gen-site.ts --check  exit 1 when one is missing or, where the sources are, stale; or when a key that used the
//                                     docs' own fallback words is in ui/locales now (take the fallback out and run it again)
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { OPEN } from '../.vitepress/switches.mts'
import { DOCS_LOCALES, SITE_PREFIX } from '../.vitepress/locales.gen.mts'
import { OPEN_SOURCE } from '../.vitepress/open-source.mts'

const docs = new URL('../', import.meta.url)
const repo = new URL('../../', docs)
const SITE = 'https://www.cloud.me'
const OUT = { words: new URL('.vitepress/site.gen.mts', docs), css: new URL('.vitepress/theme/brand.gen.css', docs), boot: new URL('.vitepress/theme-boot.gen.mts', docs), logo: new URL('public/logo.svg', docs) }
const SRC = { locale: (tag: string) => new URL(`ui/locales/${tag}.json`, repo), tokens: new URL('ui/kit/src/styles/tokens.css', repo), favicon: new URL('web/public/favicon.svg', repo),
  bgp: new URL('web/src/bgp.ts', repo), contact: new URL('web/src/content/contact.ts', repo), boot: new URL('ui/kit/src/theme-boot.ts', repo) }
/** A string constant of one of the site's modules (`export const NAME = '…'` or `export const NAME: string = '…'`), read as text: the docs do not build the site's modules. */
function siteConst(file: URL, name: string): string {
  // The repository's address is behind the site's own open-source switch: `__CMT_OPEN_SOURCE__ ? '…' : ''`.
  const m = new RegExp(`^export const ${name}(?:: string)? = (?:__CMT_OPEN_SOURCE__ \\? )?'([^']+)'(?: : '')?;$`, 'm').exec(readFileSync(file, 'utf8'))
  if (!m) throw new Error(`${file.pathname}: no export const ${name} = '…'`)
  return m[1]!
}

/**
 * The site's header: a menu of the tools under the footer's shorter title (twelve tools, batch, compare and BGP Lookup), the node map, the developers' menu (the API, the
 * docs and the guide to AI assistants) and the member's own pages. Four items fit one line from 768 px, where VitePress shows its header menu, in every language
 * (docs-audit.spec.ts measures 768, 960 and 1100 px): the long languages had no room for six separate links.
 * A tool has its short name, as on the site's tool strip and in its footer. The API check comes second, as there, once it is open to everybody (.vitepress/switches.mts).
 */
const TOOLS_MENU: [string, string][] = [['/http', 'web.tool.http.tab'], ...(OPEN['api-check'] ? [['/api-check', 'kinds.api'] as [string, string]] : []), ['/ping', 'web.tool.ping.tab'], ['/ping-stream', 'web.tool.pingStream.tab'],
  ['/tcping', 'web.tool.tcping.tab'], ['/dns', 'web.tool.dns.tab'], ['/cdn', 'web.tool.cdn.tab'], ['/trace', 'web.tool.trace.tab'], ['/hijack', 'web.tool.hijack.tab'],
  ['/ipv6', 'web.tool.ipv6.tab'], ['/encrypted-dns', 'web.tool.encdns.tab'], ['/dns-compare', 'web.tool.dnscompare.tab'], ['/tls', 'web.tool.tls.tab'],
  ['/batch', 'web.nav.batch'], ['/compare', 'web.nav.compare'], ['bgp:', 'web.nav.bgp']]
/** The title of the footer's community group (its key in ui/locales). */
const COMMUNITY = 'web.footer.communityHead'
/**
 * The docs' own words for a key the site does not have yet, by key and docs language. Empty: ui/locales has every key the
 * docs use, in every docs language. The check below has a key taken out once the site has it.
 */
const FALLBACK: Record<string, Record<string, string>> = {}
/**
 * The footer's four groups (as the site's footer, SiteFooter.vue): the title's key, then each link's place and label key.
 * A place that starts with "docs:" is a page of the docs in the same language; "bgp:" is the sister site's home in the same language
 * (web/src/bgp.ts bgpHomeHref: BGP_ORIGIN and the site's language prefix); "mailto:" is the support address (web/src/content/contact.ts
 * SUPPORT_EMAIL), whose label is the address itself (no key); "agent:" is the node software: its repository once the agent is open source (the
 * switch, .vitepress/open-source.mts; contact.ts AGENT_REPO), its install page of the docs in the same language until then (AGENT_DOCS); the
 * others are paths on the site. The groups, their links and their order are the site's (web/src/components/SiteFooter.vue): the tools with BGP
 * Lookup last; the developers' group the API, the docs and the node software; the community group's contributing a node, node map,
 * thanks, report; the about group's support address in place of a contact link (the contact page is in the legal row, as on the site).
 */
const GROUPS: [string, [string, string][]][] = [
  ['web.footer.tools', TOOLS_MENU],
  ['web.footer.developers', [['docs:api/', 'web.nav.api'], ['docs:', 'web.nav.docs'], ['agent:', OPEN_SOURCE ? 'web.footer.agent' : 'web.footer.agentDocs']]],
  [COMMUNITY, [['/nodes', 'web.nav.nodes'], ['/thanks', 'web.footer.thanks'], ['/community#report', 'web.footer.community'], ['/community', 'web.account.nav.contribute']]],
  ['web.footer.aboutHead', [['/about', 'web.footer.about'], ['/bot', 'web.footer.bot'], ['mailto:', '']]],
]
/**
 * The site's words that the docs' VitePress interface uses (config.mts): the main navigation's name, the menu button, the skip
 * link, the language menu, the theme switch's label and its three choices, the pager's name and the 404 page's title and text. The docs' own words for the rest
 * are in docs-words.json.
 */
const UI = { mainNav: 'web.nav.label', menu: 'web.nav.menu', skip: 'ui.nav.skip', langMenu: 'ui.lang.title', theme: 'ui.theme.label',
  themeAuto: 'ui.theme.auto', themeLight: 'ui.theme.bLight', themeDark: 'ui.theme.bDark',
  pager: 'ui.pagination.label', notFound: 'ui.page.notFound', notFoundBody: 'ui.page.notFoundBody' } as const
const LEGAL: [string, string][] = [['/terms', 'web.footer.terms'], ['/privacy', 'web.footer.privacy'], ['/optout', 'web.footer.optout'], ['/contact', 'web.footer.contact']]
const LATIN = 'Cloud.me Test'

/** vue-i18n's literal interpolation ({'@'}) as plain text. */
const plain = (s: string) => s.replace(/\{'([^']*)'\}/g, '$1')

function words(): { text: string; fallbacks: string[] } {
  const fallbacks = new Set<string>()
  const out: Record<string, unknown> = {}
  const bgpOrigin = siteConst(SRC.bgp, 'BGP_ORIGIN')
  const support = siteConst(SRC.contact, 'SUPPORT_EMAIL')
  const agentDocs = siteConst(SRC.contact, 'AGENT_DOCS')
  const repo = siteConst(SRC.contact, 'AGENT_REPO')
  for (const l of DOCS_LOCALES) {
    const tree = JSON.parse(readFileSync(SRC.locale(l.tag), 'utf8')) as Record<string, unknown>
    const get = (key: string): string => {
      const v = key.split('.').reduce<unknown>((n, k) => (n as Record<string, unknown> | undefined)?.[k], tree)
      if (typeof v === 'string') return plain(v)
      const f = FALLBACK[key]?.[l.tag]
      if (f) { fallbacks.add(key); return f }
      throw new Error(`ui/locales/${l.tag}.json: no ${key}`)
    }
    const site = (path: string) => `${SITE}${SITE_PREFIX[l.tag] ?? ''}${path}`
    const place = (p: string): string => (p.startsWith('docs:') ? `/${l.path ? `${l.path}/` : ''}${p.slice(5)}` : p === 'agent:' ? (OPEN_SOURCE ? repo : place(`docs:${agentDocs}`))
      : p === 'bgp:' ? `${bgpOrigin}${SITE_PREFIX[l.tag] ?? ''}/` : p === 'mailto:' ? `mailto:${support}` : site(p))
    const name = get('app.name') === LATIN ? LATIN : `${get('app.name')} ${LATIN}`
    out[l.tag] = {
      name, home: site('/'), tagline: get('web.footer.tagline'), copyright: get('web.footer.copyrightShort'),
      tools: { text: get('web.footer.tools'), items: TOOLS_MENU.map(([p, k]) => ({ text: get(k), href: place(p) })) },
      nodes: { text: get('web.nav.nodes'), href: site('/nodes') },
      developers: { text: get('web.footer.developers'), items: [{ text: get('web.nav.api'), href: place('docs:api/') }, { text: get('web.nav.docs'), href: place('docs:') },
        ...(OPEN.assistants ? [{ text: get('web.nav.assistants'), href: place('docs:guide/assistants') }] : [])] },
      account: { text: get('web.nav.account'), href: site('/account') },
      contribute: { text: get('web.account.nav.contribute'), href: site('/account/contribute') }, myNodes: { text: get('web.account.nav.nodes'), href: site('/account/nodes') },
      optout: { text: get('web.footer.optout'), href: site('/optout') }, repo,
      groups: GROUPS.map(([title, links]) => ({ title: get(title), links: links.map(([p, k]) => ({ text: k ? get(k) : support, href: place(p) })) })),
      legal: LEGAL.map(([p, k]) => ({ text: get(k), href: site(p) })),
      ui: Object.fromEntries(Object.entries(UI).map(([n, k]) => [n, get(k)])),
    }
  }
  const text = `// Generated by agent/docs/scripts/gen-site.ts from the site's texts (ui/locales) and addresses (web/src/bgp.ts, web/src/content/contact.ts); do not edit.

export interface SiteLink { text: string; href: string }
export interface SiteWords {
  name: string; home: string; tagline: string; copyright: string; tools: { text: string; items: SiteLink[] }; nodes: SiteLink
  developers: { text: string; items: SiteLink[] }; account: SiteLink; contribute: SiteLink; myNodes: SiteLink; optout: SiteLink
  /** The repository of the node software: shown only while the open-source switch is on. */
  repo: string
  groups: { title: string; links: SiteLink[] }[]; legal: SiteLink[]
  /** The site's words for VitePress's own interface (gen-site.ts UI). */
  ui: { ${Object.keys(UI).map((k) => `${k}: string`).join('; ')} }
}

/** The keys that used the docs' own fallback words in this generation (gen-site.ts FALLBACK). */
export const FALLBACK_KEYS: readonly string[] = ${JSON.stringify([...fallbacks])}

export const SITE_WORDS: Readonly<Record<string, SiteWords>> = ${JSON.stringify(out, null, 2)}
`
  return { text, fallbacks: [...fallbacks] }
}

/** The custom properties of one block of tokens.css (the first block whose selector is exactly `selector`). */
function block(css: string, selector: string): Record<string, string> {
  const at = css.indexOf(`${selector} {`)
  if (at < 0) throw new Error(`tokens.css: no "${selector}" block`)
  const body = css.slice(css.indexOf('{', at) + 1, css.indexOf('\n}', at)).replace(/\/\*[\s\S]*?\*\//g, '')
  return Object.fromEntries([...body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)].map((m) => [m[1]!, m[2]!.trim()]))
}

/** The site's sans stack for the docs: VitePress's own Inter first, the CJK faces the site self-hosts (Cmt …) and its metric fallback left out. */
const sans = (stack: string) => stack.split(',').map((f) => f.trim()).filter((f) => !/^"?(Inter Fallback|Cmt [^"]+)"?$/.test(f)).join(', ')

function brandCss(): string {
  const css = readFileSync(SRC.tokens, 'utf8')
  const light = block(css, ':root[data-theme="b-light"]')
  const dark = block(css, ':root[data-theme="b-dark"]')
  // VitePress variable → the site's token. The page of the docs is the site's surface in the light theme (white) and its page in the dark
  // one (#121316); the sidebar and code blocks one step off it.
  const common: [string, string][] = [
    ['--vp-c-divider', '--line'], ['--vp-c-border', '--line-strong'], ['--vp-c-gutter', '--line'],
    ['--vp-c-text-1', '--ink'], ['--vp-c-text-2', '--ink-2'], ['--vp-c-text-3', '--ink-3'],
    ['--vp-c-brand-1', '--brand-ink'], ['--vp-c-brand-2', '--brand-ink'], ['--vp-c-brand-3', '--brand'], ['--vp-c-brand-soft', '--brand-weak'],
    ['--vp-button-brand-bg', '--btn-bg'], ['--vp-button-brand-border', '--btn-bg'], ['--vp-button-brand-text', '--btn-ink'],
    ['--vp-button-brand-hover-bg', '--btn-hover'], ['--vp-button-brand-hover-border', '--btn-hover'], ['--vp-button-brand-hover-text', '--btn-ink'],
    ['--vp-button-brand-active-bg', '--btn-hover'], ['--vp-button-brand-active-border', '--btn-hover'], ['--vp-button-brand-active-text', '--btn-ink'],
  ]
  const grounds = { light: [['--vp-c-bg', '--surface'], ['--vp-c-bg-alt', '--page'], ['--vp-c-bg-soft', '--surface-2'], ['--vp-c-bg-elv', '--surface']],
    dark: [['--vp-c-bg', '--page'], ['--vp-c-bg-alt', '--surface'], ['--vp-c-bg-soft', '--surface-2'], ['--vp-c-bg-elv', '--surface']] } as const
  const decl = (map: readonly (readonly [string, string])[], t: Record<string, string>) => map.map(([vp, tok]) => {
    if (!t[tok]) throw new Error(`tokens.css: no ${tok}`)
    return `  ${vp}: ${t[tok]};`
  }).join('\n')
  const fonts = (sel: string, out: string) => {
    const b = block(css, sel)
    return `${out} {\n  --vp-font-family-base: ${sans(b['--font-sans']!)};\n  --vp-font-family-mono: ${b['--font-mono']};\n}`
  }
  return `/* Generated by agent/docs/scripts/gen-site.ts from the site's design tokens (ui/kit/src/styles/tokens.css); do not edit. */
:root {
${decl(grounds.light, light)}
${decl(common, light)}
}
.dark {
${decl(grounds.dark, dark)}
${decl(common, dark)}
}
${fonts(':root', ':root')}
${['zh-TW', 'ja', 'ko', 'ru'].map((l) => fonts(`:root:lang(${l})`, `:root:lang(${l})`)).join('\n')}
${spacing(css)}
`
}

/**
 * The site's spacing scale and gutters (tokens.css :root) under their own names, for the docs' own layout rules (the
 * footer): the same steps as the site's. The breakpoints have no variable (media queries cannot take one): the rules
 * write the design's 640 / 768 / 1024 / 1280 (ui/kit/src/styles/tokens.ts BREAKPOINTS).
 */
function spacing(css: string): string {
  const root = block(css, ':root')
  const names = Object.keys(root).filter((n) => /^--(space-|gap-icon$|gutter)/.test(n))
  if (!names.length) throw new Error('tokens.css: no spacing variables in :root')
  return `:root {\n${names.map((n) => `  ${n}: ${root[n]};`).join('\n')}\n}`
}

/**
 * The start script: the site's own (the reader's choice, from the site's key and cookies, on <html data-theme>), without its two parts for the site's
 * own pages (who is looking, the forms), then the class VitePress's styles go by. The text is a constant, so a policy can allow it by its hash.
 */
interface SiteBoot { WEB_BOOT: Record<string, unknown>; themeBootScript(o: Record<string, unknown>): string }
let siteBoot: SiteBoot | undefined
function bootModule(): string {
  const { cueKey: _who, cueTtl: _until, forms: _forms, ...theme } = siteBoot!.WEB_BOOT
  const text = `${siteBoot!.themeBootScript(theme)}(function(r){r.classList.toggle('dark',r.getAttribute('data-theme')==='b-dark')})(document.documentElement);`
  return `// Generated by agent/docs/scripts/gen-site.ts from the site's own start script; do not edit.

/** The script in the head of every page: the reader's theme before the page is drawn. A Content-Security-Policy allows it by its hash. */
export const THEME_BOOT: string = ${JSON.stringify(text)}
`
}

const check = process.argv.includes('--check')
const files: [URL, () => string, string][] = [
  [OUT.words, () => words().text, 'ui/locales, web/src/bgp.ts, web/src/content/contact.ts'], [OUT.css, brandCss, 'ui/kit/src/styles/tokens.css'], [OUT.boot, bootModule, 'ui/kit/src/theme-boot.ts'],
  [OUT.logo, () => readFileSync(SRC.favicon, 'utf8'), 'web/public/favicon.svg'],
]
const sourcesHere = existsSync(SRC.tokens) && existsSync(SRC.favicon) && existsSync(SRC.locale('en'))
if (sourcesHere) siteBoot = (await import(SRC.boot.href)) as SiteBoot
const problems: string[] = []
for (const [out, make, from] of files) {
  if (!sourcesHere) {
    if (!existsSync(out)) problems.push(`${out.pathname}: missing (generated in the private repository from ${from})`)
    continue
  }
  const text = make()
  if (check) {
    if (!existsSync(out) || readFileSync(out, 'utf8') !== text) problems.push(`${out.pathname}: stale (run node scripts/gen-site.ts)`)
  } else writeFileSync(out, text)
}
if (sourcesHere) {
  // The ratchet of the fallback words: once ui/locales has a key in every docs language, its fallback goes.
  for (const key of Object.keys(FALLBACK)) {
    const everywhere = DOCS_LOCALES.every((l) => typeof key.split('.').reduce<unknown>((n, k) => (n as Record<string, unknown> | undefined)?.[k], JSON.parse(readFileSync(SRC.locale(l.tag), 'utf8'))) === 'string')
    if (everywhere) problems.push(`gen-site.ts: ui/locales has ${key} in every language now: take it out of FALLBACK and run node scripts/gen-site.ts`)
  }
}
if (problems.length) {
  console.error(`gen-site: ${problems.join('\n  ')}`)
  process.exit(1)
}
// Without the site's sources (the public repository) nothing is generated, in either mode: only the four files' presence is checked.
console.log(`gen-site: ${sourcesHere ? (check ? 'ok' : 'written') : `${check ? 'ok' : 'nothing written'} (no site sources here: checked that the four files are there)`}`)

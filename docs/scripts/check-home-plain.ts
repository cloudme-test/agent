// The home pages' texts are plain text: VitePress sets the hero's title and line and each card's title and text with
// v-html, and config.mts (transformPageData) escapes the Japanese ones to put its break places in (<wbr>), where the other languages' go in
// as written. So a tag or a character reference in the frontmatter of a page with `layout: home` would be markup in seven languages and text in
// Japanese. This check keeps both the same: no "<", no character reference (&amp;, &#38;) and no legacy named reference without its semicolon (&amp, &copy2026: the
// parser decodes those too) in a text field (name, text, tagline, title, details, linkText) of the hero or the cards of any home page; a link is no text. A bare "&" is fine (R&D shows the same either way).
// Part of `pnpm run check`; exits 1 with every place that has markup. Its own samples run first.
//   node scripts/check-home-plain.ts
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { parse } from 'yaml'

/**
 * The named references the HTML parser decodes in text without a semicolon ("&amp chips", "&copy2026"): the 106 legacy names of the standard. Any other name needs its ";".
 * (&Dept, Q&A, AT&T and R&D are no references.)
 */
const LEGACY = 'AElig AMP Aacute Acirc Agrave Aring Atilde Auml COPY Ccedil ETH Eacute Ecirc Egrave Euml GT Iacute Icirc Igrave Iuml LT Ntilde Oacute Ocirc Ograve Oslash Otilde Ouml QUOT REG THORN Uacute Ucirc Ugrave Uuml Yacute aacute acirc acute aelig agrave amp aring atilde auml brvbar ccedil cedil cent copy curren deg divide eacute ecirc egrave eth euml frac12 frac14 frac34 gt iacute icirc iexcl igrave iquest iuml laquo lt macr micro middot nbsp not ntilde oacute ocirc ograve ordf ordm oslash otilde ouml para plusmn pound quot raquo reg sect shy sup1 sup2 sup3 szlig thorn times uacute ucirc ugrave uml uuml yacute yen yuml'.split(' ')

/** What makes a text markup in v-html: a "<", or a character reference with its ";". */
const MARKUP = /<|&(?:#\d+|#x[\da-f]+|[a-z][a-z\d]*);/i
/** A legacy named reference without the ";" (the names are case-sensitive). */
const LEGACY_RE = new RegExp(`&(?:${LEGACY.join('|')})`)
const isMarkup = (text: string): boolean => MARKUP.test(text) || LEGACY_RE.test(text)

/**
 * The fields of the home page that are texts: what a reader sees (hero.name, text, tagline, an action's text; a card's title, details and linkText). The other fields are not read: link, theme,
 * target, rel and the like are addresses and switches (a query string with &copy=2 in a link is no reference, and they are not shown as text); a card's icon is HTML on purpose (VitePress sets
 * a string icon with v-html: an emoji or an inline SVG), and config.mts leaves it alone, so it is the same in every language; an image is an object with a src and an alt, set as attributes.
 */
const TEXT_FIELDS = new Set(['name', 'text', 'tagline', 'title', 'details', 'linkText'])

/** The places (hero.tagline, features[1].details, ...) of a page's frontmatter whose texts have markup; none for a page that is not a home page. */
function markupIn(source: string): string[] {
  const m = /^---\r?\n([\s\S]*?)\r?\n---/.exec(source)
  if (!m) return []
  const fm = parse(m[1]!) as { layout?: unknown; hero?: unknown; features?: unknown } | null
  if (!fm || fm.layout !== 'home') return []
  const out: string[] = []
  const walk = (v: unknown, path: string, key: string): void => {
    if (typeof v === 'string') { if (TEXT_FIELDS.has(key) && isMarkup(v)) out.push(`${path}: ${v.slice(0, 60)}`) }
    else if (Array.isArray(v)) v.forEach((x, i) => walk(x, `${path}[${i}]`, key))
    else if (v && typeof v === 'object') for (const [k, x] of Object.entries(v)) walk(x, path ? `${path}.${k}` : k, k)
  }
  walk(fm.hero, 'hero', 'hero')
  walk(fm.features, 'features', 'features')
  return out
}

const home = (body: string): string => `---\nlayout: home\n${body}\n---\n`
// [a page, how many places have markup]
const SAMPLES: [string, string, number][] = [
  ['a tag in the hero line', home('hero:\n  name: A\n  tagline: "Test <b>now</b>"'), 1],
  ['a tag in a card text, the second card', home('features:\n  - title: One\n    details: fine\n  - title: Two\n    details: "x<br>y"'), 1],
  ['a tag in a card title', home('features:\n  - title: "<i>One</i>"\n    details: fine'), 1],
  ['a named reference', home('hero:\n  text: "Fish &amp; chips"'), 1],
  ['a numbered reference', home('hero:\n  text: "Fish &#38; chips"'), 1],
  ['a hexadecimal reference', home('hero:\n  text: "Fish &#x26; chips"'), 1],
  ['a lone <', home('hero:\n  tagline: "a < b"'), 1],
  ['markup in an action under hero', home('hero:\n  actions:\n    - theme: brand\n      text: "Go <b>now</b>"\n      link: ./guide/'), 1],
  ['two places', home('hero:\n  name: "<b>A</b>"\n  text: "<i>B</i>"'), 2],
  ['a legacy reference with no semicolon, then a space', home('hero:\n  text: "Fish &amp chips"'), 1],
  ['a legacy reference with no semicolon, then letters', home('hero:\n  text: "&copy2026 Cloud.me"'), 1],
  ['a legacy reference with no semicolon at the end', home('hero:\n  tagline: "a &lt"'), 1],
  ['a legacy name in other case is no reference (&DEGrees)', home('hero:\n  tagline: "R&DEGrees and &Amp"'), 0],
  ['a name that is no legacy reference (&Dept)', home('hero:\n  tagline: "R&Dept of Q&A and AT&T"'), 0],
  ['a bare & (R&D)', home('hero:\n  tagline: "R&D at 5 > 3"'), 0],
  ['a link with a query string', home('hero:\n  actions:\n    - text: Go\n      link: "./a?x=1&y=2"'), 0],
  ['a link with a legacy name in its query (&copy=2)', home('hero:\n  actions:\n    - text: Go\n      link: "./a?x=1&copy=2"'), 0],
  ['a card link with a legacy name and a reference in its query', home('features:\n  - title: One\n    details: Two\n    link: "https://x.test/?a=1&amp=2&lt;"'), 0],
  ['a link text of a card with markup', home('features:\n  - title: One\n    details: Two\n    linkText: "More <b>now</b>"'), 1],
  ['other fields (theme, target, rel) are not texts', home('hero:\n  actions:\n    - theme: "&amp"\n      text: Go\n      target: "&lt"\n      rel: "<x>"'), 0],
  ['a card\'s icon is HTML on purpose (v-html, the same in every language): not a text', home('features:\n  - icon: "<svg viewBox=\'0 0 1 1\'></svg>&amp;"\n    title: One\n    details: Two'), 0],
  ['a card\'s icon image with an alt (an attribute): not a text', home('features:\n  - icon:\n      src: /a.svg\n      alt: "Fish &amp; <b>chips</b>"\n    title: One\n    details: Two'), 0],
  ['the hero image is an object with a src and an alt', home('hero:\n  name: A\n  image:\n    src: /a.png\n    alt: "x <i>y</i>"'), 0],
  ['a card whose icon is fine and whose title has a tag', home('features:\n  - icon: "<svg></svg>"\n    title: "<b>One</b>"\n    details: Two'), 1],
  ['plain texts', home('hero:\n  name: A\n  text: B\n  tagline: C\nfeatures:\n  - title: One\n    details: Two'), 0],
  ['a comment with a tag in it', home('# <b> not a text\nhero:\n  name: A'), 0],
  ['not a home page', '---\ntitle: "<b>x</b>"\nhero:\n  name: "<b>A</b>"\n---\n', 0],
  ['no frontmatter', 'Some <b>text</b>\n', 0],
]
const failures: string[] = []
for (const [what, source, want] of SAMPLES) {
  const got = markupIn(source).length
  if (got !== want) failures.push(`self-test, ${what}: ${got} place(s) with markup, wanted ${want}`)
}

const docs = new URL('../', import.meta.url).pathname
/** Every markdown page under the docs, but not the generated, the vendored or the build's. */
function pages(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    if (e.isDirectory()) return ['node_modules', '.vitepress', 'public', 'scripts'].includes(e.name) ? [] : pages(join(dir, e.name))
    return e.name.endsWith('.md') && e.name !== 'README.md' ? [join(dir, e.name)] : []
  })
}
let homes = 0
for (const file of pages(docs)) {
  const source = readFileSync(file, 'utf8')
  const bad = markupIn(source)
  if (/^---\r?\n[\s\S]*?\blayout:\s*home\b/.test(source)) homes++
  for (const b of bad) failures.push(`${relative(docs, file)}: markup in ${b}`)
}
if (homes === 0) failures.push('no page with layout: home found: the check looks at nothing')

if (failures.length) {
  console.error(`check-home-plain: ${failures.length} problem(s)\n  ${failures.join('\n  ')}`)
  process.exit(1)
}
console.log(`check-home-plain: ok (${SAMPLES.length} samples, ${homes} home pages)`)

// The docs theme's CSS keeps `overflow-wrap: anywhere` for long strings only: plain text, the header's title,
// the footer's group titles, links and tagline, the sidebar's and the pager's labels, takes `overflow-wrap: break-word`, which still breaks a
// word that is wider than its block (the blocks of the theme are not table cells, where the two differ in the table's column widths) but
// leaves the min-content width of a box to its words, so that a flex or grid item is not shrunk below a word by the mere possibility of a
// break. What this check refuses, each by whatever name:
//   overflow-wrap: anywhere, word-wrap: anywhere   break anywhere
//   word-break: break-all, word-break: break-word  break anywhere (break-word is `anywhere` by another name)
//   line-break: anywhere                           a soft wrap opportunity after every character
// and, by default deny, any value of those four properties that is not a keyword known to be safe (SAFE below: normal, break-word, keep-all,
// auto-phrase, auto, loose, strict, and the CSS-wide inherit, initial, unset, revert, revert-layer): a var() (`--x: anywhere` then
// `overflow-wrap: var(--x)`), a v-bind() (a .vue style compiles it to a var()), an attr() or env(), a `${}` interpolation, a variable, a
// typo. Write the keyword. Only the selectors of ALLOWED (URLs, hashes, ids and the like; none yet) may carry what is refused here.
// Rules nested in rules (CSS nesting, `&`, @media inside a rule) are resolved to the selectors they apply to ("`.a .b`", "`.a:hover`").
// What it reads: every .css, .vue (its <style> blocks as CSS; the rest, the template and the script, as script), .mts and .ts file under
// .vitepress/ (not dist, cache, node_modules), and the .css files under public/. The same four properties are read where they are written
// inline, in a .vue, .mts or .ts file: a style="" attribute or a
// :style binding, a camelCase style property (overflowWrap: 'anywhere', el.style.wordBreak = '…'), a bracket key (style['word-break'] = '…'),
// setProperty(), and CSS in a string (the config's head). An inline style has no selector, so ALLOWED cannot allow it: a long string that
// needs `anywhere` gets a class, a rule in a stylesheet and a line in ALLOWED. Not read: the default theme's own CSS (VitePress's), the pages'
// markdown, properties written with CSS escapes or assembled from pieces at run time. Part of `pnpm run check`; exits 1 with file:line for
// every use. Comments are cut out string-aware (a quote, a template literal: `'scripts/**'` starts no comment), as far as a scanner that is no
// parser can: a regular expression literal that holds a quote can still put it out of step for the rest of its line. The scanner is tested on
// samples of its own each time it runs.
//   node scripts/check-overflow-wrap.ts
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

/** The selectors that may carry `anywhere`, each with why (a long string that has no break place of its own). None in the theme yet. */
export const ALLOWED: Readonly<Record<string, string>> = {}

/** What a file is: a stylesheet, a .vue file (styles and script), or script (.mts, .ts: no CSS of its own, but strings with some). */
export type Kind = 'css' | 'vue' | 'script'

const blank = (s: string): string => s.replace(/[^\n]/g, ' ')

/** The values every CSS property takes. */
const CSS_WIDE = ['inherit', 'initial', 'unset', 'revert', 'revert-layer']
/** The properties that can break anywhere, and the keywords of each that do not: any other value is refused (a var() and the like cannot be read). */
const SAFE: Readonly<Record<string, readonly string[]>> = {
  'overflow-wrap': ['normal', 'break-word', ...CSS_WIDE],
  'word-wrap': ['normal', 'break-word', ...CSS_WIDE],
  'word-break': ['normal', 'keep-all', 'auto-phrase', ...CSS_WIDE],
  'line-break': ['auto', 'loose', 'normal', 'strict', ...CSS_WIDE],
}
const CAMEL: Readonly<Record<string, string>> = { overflowWrap: 'overflow-wrap', wordWrap: 'word-wrap', wordBreak: 'word-break', lineBreak: 'line-break' }

/** "property: value" when the declaration is of a wrapping property and its value is not a keyword known to be safe, else null. */
function wraps(property: string, value: string): string | null {
  const raw = property.trim()
  const prop = (Object.hasOwn(CAMEL, raw) ? CAMEL[raw]! : raw).toLowerCase()
  if (!Object.hasOwn(SAFE, prop)) return null
  const v = value.replace(/\s+/g, ' ').trim().replace(/\s*!important$/i, '').replace(/^(['"`])(.*)\1$/, '$2').trim()
  return SAFE[prop]!.includes(v.toLowerCase()) ? null : `${prop}: ${v}`
}

/**
 * The text with its comments blanked out (spaces, newlines kept, so that an offset is still its line): block comments always, line comments
 * when `line`, and not what is inside a string (a quote, and with `template` a backtick: `'scripts/**'` and `'a // b'` hold no comment).
 * A quote closes at its twin or at the end of the line (a template literal may run on), after a backslash the next character is skipped.
 */
function strip(text: string, line: boolean, template: boolean): string {
  let out = ''
  let quote = ''
  for (let i = 0; i < text.length; i++) {
    const c = text[i]!
    if (quote) {
      out += c
      if (c === '\\' && i + 1 < text.length) out += text[++i]!
      else if (c === quote || (c === '\n' && quote !== '`')) quote = ''
    } else if (c === '"' || c === "'" || (template && c === '`')) {
      quote = c
      out += c
    } else if (c === '/' && text[i + 1] === '*') {
      const end = text.indexOf('*/', i + 2)
      const stop = end < 0 ? text.length : end + 2
      out += blank(text.slice(i, stop))
      i = stop - 1
    } else if (line && c === '/' && text[i + 1] === '/' && text[i - 1] !== '\\') {
      const end = text.indexOf('\n', i)
      const stop = end < 0 ? text.length : end
      out += blank(text.slice(i, stop))
      i = stop - 1
    } else out += c
  }
  return out
}

/** The text of a file without its comments, each part by the rules of what it is: CSS (block comments), script (and line comments), HTML (<!-- -->). */
function uncomment(text: string, kind: Kind): string {
  if (kind === 'css') return strip(text, false, false)
  if (kind === 'script') return strip(text, true, true)
  const html = (t: string): string => t.replace(/<!--[\s\S]*?-->/g, blank)
  let out = ''
  let at = 0
  for (const m of text.matchAll(/(<(style|script)\b[^>]*>)([\s\S]*?)<\/\2>/g)) {
    const body = m.index + m[1]!.length
    out += html(text.slice(at, body)) + strip(m[3]!, m[2] === 'script', m[2] === 'script')
    at = body + m[3]!.length
  }
  return out + html(text.slice(at))
}

/** The top-level parts of a selector list (commas inside :is(…) and the like do not split it). */
function splitSelectors(list: string): string[] {
  const parts: string[] = []
  let depth = 0
  let from = 0
  for (let i = 0; i < list.length; i++) {
    const c = list[i]!
    if (c === '(' || c === '[') depth++
    else if (c === ')' || c === ']') depth--
    else if (c === ',' && depth === 0) { parts.push(list.slice(from, i)); from = i + 1 }
  }
  parts.push(list.slice(from))
  return parts.map((p) => p.replace(/\s+/g, ' ').trim()).filter(Boolean)
}

/** The selectors a nested rule applies to: `&` is the parent's, a rule without one is a descendant of it. */
function resolve(prelude: string, parents: readonly string[]): string[] {
  const own = splitSelectors(prelude)
  if (!parents.length) return own
  return own.flatMap((s) => parents.map((p) => (s.includes('&') ? s.replaceAll('&', p) : `${p} ${s}`)))
}

interface Hit { at: number; what: string; selectors: string[] }

/** The wrapping declarations of a stylesheet (nesting resolved); `base` is where its text starts in the file. */
function cssHits(css: string, base: number): Hit[] {
  const hits: Hit[] = []
  const scopes: string[][] = [[]]
  let start = 0
  let quote = ''
  let paren = 0
  const declaration = (end: number): void => {
    const text = css.slice(start, end)
    const colon = text.indexOf(':')
    if (colon < 1) return
    const what = wraps(text.slice(0, colon), text.slice(colon + 1))
    if (what) hits.push({ at: base + start + (text.length - text.trimStart().length), what, selectors: scopes[scopes.length - 1]! })
  }
  for (let i = 0; i < css.length; i++) {
    const c = css[i]!
    if (quote) {
      if (c === '\\') i++
      else if (c === quote) quote = ''
      continue
    }
    if (c === '"' || c === "'") quote = c
    else if (c === '(') paren++
    else if (c === ')') paren = Math.max(0, paren - 1)
    else if (paren === 0 && c === ';') { declaration(i); start = i + 1 }
    else if (paren === 0 && c === '{') {
      const prelude = css.slice(start, i).replace(/\s+/g, ' ').trim()
      const parent = scopes[scopes.length - 1]!
      // An at-rule (@media, @supports, @layer) applies what is inside it to the same selectors.
      scopes.push(prelude.startsWith('@') ? parent : resolve(prelude, parent))
      start = i + 1
    } else if (paren === 0 && c === '}') {
      declaration(i)
      if (scopes.length > 1) scopes.pop()
      start = i + 1
    }
  }
  declaration(css.length)
  return hits
}

const INLINE_KEBAB = /(?<![\w-])(overflow-wrap|word-wrap|word-break|line-break)['"]?\s*:\s*['"]?([^;"'`}\n]*)/gi
// The value is whatever follows, up to the next , ; } ) or line: a quoted keyword, or an expression that cannot be read (and is refused).
const INLINE_CAMEL = /\b(overflowWrap|wordWrap|wordBreak|lineBreak)['"`]?\s*(?::|=(?!=))\s*([^,;})\n]*)/g
const INLINE_INDEX = /\[\s*(['"`])(overflow-wrap|word-wrap|word-break|line-break|overflowWrap|wordWrap|wordBreak|lineBreak)\1\s*\]\s*=(?!=)\s*([^,;})\n]*)/g
const INLINE_SET = /\bsetProperty\(\s*(['"`])(overflow-wrap|word-wrap|word-break|line-break)\1\s*,\s*([^;)\n]*)/gi

/** The wrapping declarations written inline: in a style attribute or binding, a camelCase style property, setProperty(), or CSS in a string. */
function inlineHits(text: string): Hit[] {
  const hits: Hit[] = []
  const add = (at: number, what: string | null): void => { if (what) hits.push({ at, what: `${what} (inline)`, selectors: [] }) }
  for (const m of text.matchAll(INLINE_KEBAB)) add(m.index, wraps(m[1]!, m[2]!))
  for (const m of text.matchAll(INLINE_CAMEL)) add(m.index, wraps(m[1]!, m[2]!))
  for (const m of text.matchAll(INLINE_SET)) add(m.index, wraps(m[2]!, m[3]!))
  for (const m of text.matchAll(INLINE_INDEX)) add(m.index, wraps(m[2]!, m[3]!))
  return hits
}

/** The wrapping declarations of one file's text, on selectors that are not allowed: "line: what on selectors". */
export function scan(text: string, kind: Kind, allowed: Readonly<Record<string, string>> = ALLOWED): string[] {
  const clean = uncomment(text, kind)
  const hits: Hit[] = []
  if (kind === 'css') hits.push(...cssHits(clean, 0))
  else {
    // The <style> blocks of a .vue file are CSS (and blanked out of what is read as script); the rest of it, and every .mts and .ts file, is script.
    let rest = clean
    if (kind === 'vue') {
      for (const m of clean.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style>/g)) {
        const from = m.index + m[0].indexOf('>') + 1
        hits.push(...cssHits(m[1]!, from))
        rest = rest.slice(0, from) + blank(m[1]!) + rest.slice(from + m[1]!.length)
      }
    }
    hits.push(...inlineHits(rest))
  }
  const lines = (at: number): number => text.slice(0, at).split('\n').length
  return hits
    .filter((h) => !(h.selectors.length && h.selectors.every((s) => Object.hasOwn(allowed, s))))
    .sort((a, b) => a.at - b.at)
    .map((h) => `${lines(h.at)}: ${h.what} on ${h.selectors.length ? h.selectors.map((s) => `"${s}"`).join(', ') : 'no selector'}`)
}

/** The scanner on texts of its own, so that the lock is tested too: what it must flag, and what it must let through. */
function selfTest(): string[] {
  const failures: string[] = []
  const want = (what: string, got: string[], n: number, mentions = ''): void => {
    if (got.length !== n) failures.push(`${what}: ${got.length} found, wanted ${n} (${got.join('; ')})`)
    else if (mentions && !got.join('\n').includes(mentions)) failures.push(`${what}: found ${got.join('; ')}, wanted it to name ${mentions}`)
  }
  const css = (text: string, allowed: Readonly<Record<string, string>> = {}): string[] => scan(text, 'css', allowed)
  // The properties and the values.
  want('overflow-wrap: anywhere', css('.a { color: red; overflow-wrap: anywhere; }'), 1)
  want('word-wrap: anywhere', css('.a { word-wrap: anywhere }'), 1)
  want('word-break: break-word (anywhere by another name)', css('.a { word-break: break-word }'), 1)
  want('word-break: break-all', css('.a { word-break: break-all }'), 1)
  want('line-break: anywhere', css('.a { line-break: anywhere }'), 1)
  want('!important and capitals', css('.a { OVERFLOW-WRAP : Anywhere !important }'), 1)
  want('overflow-wrap: break-word', css('.a { overflow-wrap: break-word; word-break: keep-all; line-break: strict }'), 0)
  want('word-break: normal, overflow-wrap: normal', css('.a { word-break: normal; overflow-wrap: normal }'), 0)
  // A custom property cannot carry it past the check.
  want('--x: anywhere, then var(--x)', css(':root { --x: anywhere }\n.a { overflow-wrap: var(--x) }'), 1, '.a')
  want('var() with a fallback', css('.a { word-break: var(--wb, normal) }'), 1)
  want('a custom property that is no wrapping property', css(':root { --x: anywhere }\n.a { color: var(--x) }'), 0)
  // Where: media queries, selector lists, comments, strings, the allowed list.
  want('in a media query, two selectors', css('@media (min-width: 1px) {\n  .a, .b > c { overflow-wrap:anywhere }\n}'), 1)
  want('in a comment', css('/* overflow-wrap: anywhere */ .a { color: red }'), 0)
  want('after a string with a brace', css('.a::before { content: "}"; overflow-wrap: anywhere }'), 1)
  want('after a url with a semicolon', css('.a { background: url(data:image/png;base64,AAA); overflow-wrap: anywhere }'), 1)
  want('allowed selector', css('.url { overflow-wrap: anywhere }', { '.url': 'a long link' }), 0)
  want('allowed selector among others', css('.url, .a { overflow-wrap: anywhere }', { '.url': 'a long link' }), 1)
  want('a selector that is a property of Object.prototype', css('constructor { overflow-wrap: anywhere }'), 1)
  // Nesting.
  want('a declaration beside a nested rule', css('.a { overflow-wrap: anywhere; .b { color: red } }'), 1, '".a"')
  want('a nested rule', css('.a { .b { overflow-wrap: anywhere } }'), 1, '".a .b"')
  want('a nested rule with &', css('.a { &:hover { word-break: break-all } }'), 1, '".a:hover"')
  want('a media query inside a rule', css('.a { @media (min-width: 1px) { overflow-wrap: anywhere } }'), 1, '".a"')
  want('a nested rule that is allowed', css('.a { .b { overflow-wrap: anywhere } }', { '.a .b': 'a long link' }), 0)
  want('a nested rule is not its bare selector', css('.a { .b { overflow-wrap: anywhere } }', { '.b': 'a long link' }), 1)
  want('a nested list', css('.a, .c { .b, & > .d { overflow-wrap: anywhere } }'), 1, '".a .b", ".c .b", ".a > .d", ".c > .d"')
  // .vue files: the style blocks are CSS, the rest is script.
  const vue = (text: string): string[] => scan(text, 'vue', {})
  want('.vue style block', vue('<template><p class="a">{{ x }}</p></template>\n<style>\n.a { overflow-wrap: anywhere }\n</style>'), 1)
  want('.vue style block, nested', vue('<template><p/></template>\n<style scoped>\n.a { .b { word-break: break-all } }\n</style>'), 1, '".a .b"')
  want('.vue style attribute', vue('<template><p style="overflow-wrap: anywhere">x</p></template>'), 1, 'inline')
  want('.vue style attribute, no space', vue('<template><p style="word-break:break-all">x</p></template>'), 1)
  want('.vue :style binding', vue('<template><p :style="{ wordBreak: \'break-all\' }">x</p></template>'), 1)
  want('.vue script', vue('<script setup>\nel.style.setProperty("overflow-wrap", "anywhere")\n</script>'), 1)
  want('.vue style attribute that is fine', vue('<template><p style="word-break: keep-all; overflow-wrap: break-word">x</p></template>'), 0)
  want('.vue html comment', vue('<template><!-- overflow-wrap: anywhere --><p/></template>'), 0)
  // Script (.mts, .ts): CSS in a string (the config's head), style properties.
  const script = (text: string): string[] => scan(text, 'script', {})
  want('CSS in a string of the config', script("head: [['style', {}, '.x { overflow-wrap: anywhere }']]"), 1)
  want('a camelCase style property', script("const s = { overflowWrap: 'anywhere' }"), 1)
  want('a bracket key', script("el.style['word-break'] = 'break-all'"), 1)
  want('a camelCase assignment', script("el.style.overflowWrap = 'anywhere'"), 1)
  want('a quoted kebab key', script("const s = { 'word-break': 'break-all' }"), 1)
  want('setProperty', script("el.style.setProperty('word-break', 'break-all')"), 1)
  want('a // comment', script('// overflow-wrap: anywhere\nconst a = 1'), 0)
  want('a /* */ comment', script('/* word-break: break-all */\nconst a = 1'), 0)
  want('a url in a string', script("const u = 'https://x.test/overflow-wrap'"), 0)
  want('script that is fine', script("const s = { overflowWrap: 'break-word', wordBreak: 'keep-all' }"), 0)
  // Default deny: a value that is not a known safe keyword is refused, whatever it is made of (v-bind() compiles to a var(), attr() and
  // an interpolation are no more readable).
  want('v-bind() in a .vue style', vue('<template><p/></template>\n<style>\n.a { overflow-wrap: v-bind(w) }\n</style>'), 1, 'v-bind(w)')
  want('v-bind() with quotes in a .vue style', vue("<template><p/></template>\n<style>\n.a { word-break: v-bind('wb') }\n</style>"), 1)
  want('attr()', css('.a { word-break: attr(data-wb) }'), 1)
  want('env()', css('.a { line-break: env(x) }'), 1)
  want('an unknown keyword', css('.a { overflow-wrap: sideways }'), 1)
  want('an empty value', css('.a { overflow-wrap: }'), 1)
  want('an interpolation in a string', script('const s = `.a { overflow-wrap: ${w} }`'), 1)
  want('an interpolation in an attribute', vue('<template><p :style="`word-break: ${w}`">x</p></template>'), 1)
  want('a variable as the value of a style property', script('el.style.wordBreak = mode'), 1)
  want('a variable in an object', script('const s = { overflowWrap: w }'), 1)
  want('a variable in setProperty', script("el.style.setProperty('word-break', mode)"), 1)
  want('every safe keyword', css('.a { overflow-wrap: normal; overflow-wrap: break-word; word-wrap: break-word; word-break: normal; word-break: keep-all; word-break: auto-phrase; line-break: auto; line-break: loose; line-break: normal; line-break: strict; line-break: inherit; word-break: initial; overflow-wrap: unset; word-break: revert; line-break: revert-layer }'), 0)
  want('break-word is safe for overflow-wrap only', css('.a { overflow-wrap: break-word }\n.b { word-break: break-word }'), 1, '".b"')
  want('a comparison is no style property', script("if (el.style.wordBreak === 'keep-all') x()"), 0)
  // Comments: a string is not searched for them.
  want('a /** in a string, a comment further on (config.mts: \'scripts/**\')',
    script("const srcExclude = ['scripts/**']\nconst css = '.a { overflow-wrap: anywhere }'\n/* a comment */\nconst b = 1"), 1)
  want('a // in a string', script("const a = 'a // b'; const css = '.x { word-break: break-all }'"), 1)
  want('a // in a template string', script('const a = `a // b ${1}`; const css = ".x { word-break: break-all }"'), 1)
  want('an escaped quote in a string', script("const a = 'it\\'s /*'; const css = '.x { word-break: break-all }'\n/* c */"), 1)
  want('a comment that holds a quote', script("// it's a comment\nconst css = '.x { word-break: break-all }'"), 1)
  want('a real block comment still hides', script("const a = 1 /* '.x { word-break: break-all }' */"), 0)
  want('a real line comment still hides', script("const a = 1 // '.x { word-break: break-all }'"), 0)
  want('a /* in a CSS string', css('.a::before { content: "/*"; overflow-wrap: anywhere }\n/* c */'), 1)
  want('url(//…) with a space in a .vue style', vue('<template><p/></template>\n<style>\n.a { background: url( //cdn.test/x.png ); overflow-wrap: anywhere }\n</style>'), 1)
  want('url(//…) in a stylesheet', css('.a { background: url( //cdn.test/x.png ); overflow-wrap: anywhere }'), 1)
  want('an apostrophe in a .vue template', vue("<template><p>Don't</p></template>\n<style>\n/* c */\n.a { overflow-wrap: anywhere }\n</style>"), 1)
  want('a /** in the script of a .vue file, a comment in its style',
    vue("<script setup>\nconst g = 'scripts/**'\n</script>\n<style>\n.a { overflow-wrap: anywhere }\n/* c */\n</style>"), 1)
  want('a line comment in the script of a .vue file', vue("<script setup>\n// el.style.wordBreak = 'break-all'\n</script>"), 0)
  // A regular expression literal that ends in \// is no line comment (the code after it on the line is read), a real comment after it still is.
  want('a regex literal that ends in an escaped //', script("const re = /^https?:\\/\\//; const css = '.x { word-break: break-all }'"), 1)
  want('a real comment after a regex literal', script("const re = /^https?:\\/\\//; // el.style.wordBreak = 'break-all'"), 0)
  // Style properties by their camelCase name, quoted or in brackets.
  want('a quoted camelCase key', script("const s = { 'overflowWrap': 'anywhere' }"), 1)
  want('a double-quoted camelCase key', script('const s = { "wordBreak": "break-all" }'), 1)
  want('a camelCase bracket key', script("el.style['wordBreak'] = 'break-all'"), 1)
  want('a camelCase bracket key, safe value', script("el.style['wordBreak'] = 'keep-all'"), 0)
  // The line of a use.
  const line = css('.a { color: red }\n\n.b {\n  overflow-wrap: anywhere;\n}')[0] ?? ''
  if (!line.startsWith('4: ')) failures.push(`the line of a use: ${line}`)
  const vueLine = vue('<template>\n<p/>\n</template>\n<style>\n.a {\n  word-break: break-all;\n}\n</style>')[0] ?? ''
  if (!vueLine.startsWith('6: ')) failures.push(`the line of a use in a .vue file: ${vueLine}`)
  return failures
}

const docs = fileURLToPath(new URL('../', import.meta.url))

/** The files the check reads: .vitepress/ (css, vue, mts, ts; not its build output) and the css files of public/. */
function* files(dir: string, ext: RegExp, skip: ReadonlySet<string>): Generator<string> {
  for (const name of readdirSync(dir).sort()) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) {
      if (!skip.has(name)) yield* files(p, ext, skip)
    } else if (ext.test(name)) yield p
  }
}

const problems = selfTest().map((f) => `self-test, ${f}`)
let n = 0
const read = (file: string): void => {
  n++
  const kind: Kind = file.endsWith('.css') ? 'css' : file.endsWith('.vue') ? 'vue' : 'script'
  for (const hit of scan(readFileSync(file, 'utf8'), kind)) {
    problems.push(`${relative(docs, file)}:${hit}: plain text takes overflow-wrap: break-word, a value that is no known safe keyword (SAFE) is refused, and anywhere only on the selectors of ALLOWED in scripts/check-overflow-wrap.ts`)
  }
}
for (const file of files(join(docs, '.vitepress'), /\.(css|vue|mts|ts)$/, new Set(['dist', 'cache', 'node_modules']))) read(file)
for (const file of files(join(docs, 'public'), /\.css$/, new Set())) read(file)
if (problems.length) {
  console.error(`check-overflow-wrap: ${problems.length} problem(s)\n  ${problems.join('\n  ')}`)
  process.exit(1)
}
console.log(`check-overflow-wrap: ok (${n} files, ${Object.keys(ALLOWED).length} allowed selectors)`)

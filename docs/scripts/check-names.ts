// One thing, one name: the docs call the site's tools and its pages for hosts what the site calls them, in every language. The names are the
// site's own (.vitepress/site.gen.mts, made from ui/locales by gen-site.ts), so a tool the site renames or adds fails here until the pages follow.
//   node scripts/check-names.ts      part of `pnpm run check`; exits 1 with every name that is missing
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import DOCS_WORDS from '../.vitepress/docs-words.json' with { type: 'json' }
import { DOCS_LOCALES } from '../.vitepress/locales.gen.mts'
import { SITE_WORDS } from '../.vitepress/site.gen.mts'

const root = fileURLToPath(new URL('..', import.meta.url))
const problems: string[] = []
/** What the tools menu has besides the tools: two ways to run them, and the sister site. */
const NO_TOOL = /\/(?:batch|compare)$|^https:\/\/bgp\./

for (const l of DOCS_LOCALES) {
  const s = SITE_WORDS[l.tag]!
  const dir = l.path ? `${l.path}/` : ''
  const read = (page: string) => readFileSync(join(root, dir, page), 'utf8')
  // The table of tools: the first cell is the site's name, alone or followed by a bracket (网站测速（HTTP）).
  const cells = read('guide/tools.md').split('\n').filter((x) => x.startsWith('| ')).map((x) => x.slice(2).split(' |')[0]!)
  for (const tool of s.tools.items.filter((t) => !NO_TOOL.test(t.href))) {
    if (!cells.some((c) => c === tool.text || /^ ?[(（]/.test(c.slice(tool.text.length)) && c.startsWith(tool.text))) problems.push(`${dir}guide/tools.md: no row "${tool.text}" (${tool.href}) in the table of tools`)
  }
  // The way to a token, and the request not to be tested: the names the reader sees there, and the addresses.
  const wants: [string, string[]][] = [
    ['nodes/install.md', [s.account.text, s.contribute.text, s.contribute.href, s.myNodes.text]], ['nodes/android.md', [s.myNodes.text]],
    ['nodes/upgrades.md', [s.myNodes.text]], ['nodes/rules.md', [s.account.text, s.myNodes.text]], ['webmasters.md', [s.optout.href]], ['index.md', [s.contribute.text]],
  ]
  for (const [page, names] of wants) {
    const text = read(page)
    for (const name of names) if (!text.includes(name)) problems.push(`${dir}${page}: does not say "${name}", the site's name or address`)
  }
  const group = (DOCS_WORDS as unknown as Record<string, { sidebar: { sections: Record<string, string> } }>)[l.tag]!.sidebar.sections.node
  if (group !== s.contribute.text) problems.push(`.vitepress/docs-words.json: the ${l.tag} sidebar group is "${group}", the site says "${s.contribute.text}"`)
}
if (problems.length) {
  for (const p of problems) console.error(`check-names: ${p}`)
  process.exit(1)
}
console.log(`check-names: ok (the site's tools and its pages for hosts have the site's names in ${DOCS_LOCALES.length} languages)`)

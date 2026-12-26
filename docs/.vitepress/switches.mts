// What the docs do not publish yet. A new part of the site opens to some accounts first; until it is open to everybody its switch is false here, and
// until then
//   - its page is in no build, in no sidebar and not in llms.txt (PAGE_OF),
//   - the passages about it on other pages are left out: they stand in blocks, <!-- assistants: on --> … <!-- assistants: end --> (open-source-blocks.mts),
//   - the API reference is made without the API check (scripts/api-check-spec.mjs) and without the field that says whether macOS is offered (gen-api.mjs).
// To open one: set it to true, run `pnpm run gen` and commit what it writes, then build and publish the docs. Whether the agent is open source is another question, with a file of
// its own (open-source.mts), because the site's build reads that one too.
export type Switch = 'api-check' | 'assistants' | 'macos'
export const OPEN: Readonly<Record<Switch, boolean>> = {
  'api-check': true,
  assistants: true,
  // On with the first release that has builds for macOS.
  macos: false,
}
const PAGE_OF: Readonly<Record<Switch, string>> = {
  'api-check': 'guide/api-check',
  assistants: 'guide/assistants',
  macos: 'nodes/macos',
}
export const SWITCHES = Object.keys(OPEN) as readonly Switch[]
/** The pages that are not published now, by their path in pages.mts. */
export const CLOSED_PAGES: readonly string[] = SWITCHES.filter((s) => !OPEN[s]).map((s) => PAGE_OF[s])

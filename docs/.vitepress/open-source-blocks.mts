// What the switches change in the pages, shared by config.mts and the checks (scripts/check-open-source.ts, scripts/check-api-check.ts): the
// open-source switch (open-source.mts) and that of the API check (api-check.mts). A page marks the text that depends on a switch with blocks, each marker
// on a line of its own (the zh-tw generation leaves the ASCII markers alone):
//   <!-- open-source: on -->   only once the agent is open source   <!-- open-source: end -->
//   <!-- open-source: off -->  only until then                      <!-- open-source: end -->
// and the same with `api-check`. A block may stand inside one of the other switch, not inside one of its own. A single line, such as a row in the middle
// of a table, which a marker on a line of its own would end where the sources are read as they are (GitHub), has its marker at its end instead:
//   | API check | … | <!-- api-check: on -->
// The markers go away in both states, so the built pages never show them.
import { API_CHECK } from './api-check.mts'

const MARKER = /^<!-- (open-source|api-check): (on|off|end) -->$/
const AT_END = /^(.*\S)\s*<!-- (open-source|api-check): (on|off) -->$/
type Switch = 'open-source' | 'api-check'

/** The page source with the blocks of the other states and every marker removed; throws on unbalanced markers. */
export function selectBlocks(src: string, state: Readonly<Record<Switch, boolean>>, file = 'page'): string {
  const out: string[] = []
  const open = new Map<Switch, 'on' | 'off'>()
  const shown = (name: Switch, kind: 'on' | 'off'): boolean => (kind === 'on') === state[name]
  src.split('\n').forEach((line, i) => {
    const m = MARKER.exec(line.trim())
    if (!m) {
      const one = AT_END.exec(line)
      if ([...open].every(([name, kind]) => shown(name, kind)) && (!one || shown(one[2] as Switch, one[3] as 'on' | 'off'))) out.push(one ? one[1]! : line)
      return
    }
    const name = m[1] as Switch
    const kind = m[2] as 'on' | 'off' | 'end'
    if (kind === 'end') {
      if (!open.delete(name)) throw new Error(`${file}:${i + 1}: <!-- ${name}: end --> without an open block`)
    } else {
      if (open.has(name)) throw new Error(`${file}:${i + 1}: <!-- ${name}: ${kind} --> inside an open <!-- ${name}: ${open.get(name)} --> block`)
      open.set(name, kind)
    }
  })
  for (const [name, kind] of open) throw new Error(`${file}: <!-- ${name}: ${kind} --> is never closed with <!-- ${name}: end -->`)
  return out.join('\n')
}

/** The page source as it is published: the open-source blocks of the state given, those of the API check as its switch says. */
export const selectOpenSource = (src: string, openSource: boolean, file = 'page'): string => selectBlocks(src, { 'open-source': openSource, 'api-check': API_CHECK }, file)

/**
 * The public repository and image addresses that nothing published may contain before open-sourcing, also
 * written with an escaped or percent-encoded slash (JSON in scripts, encoded links).
 */
export const PUBLIC_REPO_RE = /(github\.com|ghcr\.io)(\/|\\\/|%2f)cloudme-test/i

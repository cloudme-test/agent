// What the switches change in the pages, shared by config.mts and scripts/check-open-source.ts: the open-source switch (open-source.mts) and those of
// what is not open to everybody yet (switches.mts). A page marks the text that depends on a switch with blocks, each marker on a line of its own (the
// zh-tw generation leaves the ASCII markers alone):
//   <!-- open-source: on -->   only once the agent is open source   <!-- open-source: end -->
//   <!-- open-source: off -->  only until then                      <!-- open-source: end -->
// and the same with the name of any other switch. A block may stand inside one of another switch, not inside one of its own. A single line, such as a row
// in the middle of a table, which a marker on a line of its own would end where the sources are read as they are (GitHub), has its marker at its end:
//   | Calls of AI assistants | 30 days | <!-- assistants: on -->
// The markers go away in both states, so the built pages never show them.
import { OPEN, SWITCHES, type Switch } from './switches.mts'

type Name = 'open-source' | Switch
const NAMES = ['open-source', ...SWITCHES].join('|')
const MARKER = new RegExp(`^<!-- (${NAMES}): (on|off|end) -->$`)
const AT_END = new RegExp(`^(.*\\S)\\s*<!-- (${NAMES}): (on|off) -->$`)

/** The page source with the blocks of the other states and every marker removed; throws on unbalanced markers. */
export function selectBlocks(src: string, state: Readonly<Record<Name, boolean>>, file = 'page'): string {
  const out: string[] = []
  const open = new Map<Name, 'on' | 'off'>()
  const shown = (name: Name, kind: 'on' | 'off'): boolean => (kind === 'on') === state[name]
  src.split('\n').forEach((line, i) => {
    const m = MARKER.exec(line.trim())
    if (!m) {
      const one = AT_END.exec(line)
      if ([...open].every(([name, kind]) => shown(name, kind)) && (!one || shown(one[2] as Name, one[3] as 'on' | 'off'))) out.push(one ? one[1]! : line)
      return
    }
    const name = m[1] as Name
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

/** The page source as it is published: the open-source blocks of the state given, the others as their switches say. */
export const selectOpenSource = (src: string, openSource: boolean, file = 'page'): string => selectBlocks(src, { 'open-source': openSource, ...OPEN }, file)

/**
 * The public repository and image addresses that nothing published may contain before open-sourcing, also
 * written with an escaped or percent-encoded slash (JSON in scripts, encoded links).
 */
export const PUBLIC_REPO_RE = /(github\.com|ghcr\.io)(\/|\\\/|%2f)cloudme-test/i

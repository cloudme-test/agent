// What the open-source switch (open-source.mts) changes in the pages, shared by config.mts and
// scripts/check-open-source.ts. A page marks the text that depends on the switch with blocks, each marker on a line of
// its own (the zh-tw generation leaves the ASCII markers alone):
//   <!-- open-source: on -->   only once the agent is open source   <!-- open-source: end -->
//   <!-- open-source: off -->  only until then                      <!-- open-source: end -->
// Blocks do not nest. The markers go away in both states, so the built pages never show them.

const MARKER = /^<!-- open-source: (on|off|end) -->$/

/** The page source with the blocks of the other state and every marker line removed; throws on unbalanced markers. */
export function selectOpenSource(src: string, openSource: boolean, file = 'page'): string {
  const out: string[] = []
  let block: 'on' | 'off' | null = null
  src.split('\n').forEach((line, i) => {
    const m = MARKER.exec(line.trim())
    if (!m) {
      if (block === null || (block === 'on') === openSource) out.push(line)
      return
    }
    const kind = m[1] as 'on' | 'off' | 'end'
    if (kind === 'end') {
      if (block === null) throw new Error(`${file}:${i + 1}: <!-- open-source: end --> without an open block`)
      block = null
    } else {
      if (block !== null) throw new Error(`${file}:${i + 1}: <!-- open-source: ${kind} --> inside an open <!-- open-source: ${block} --> block`)
      block = kind
    }
  })
  if (block !== null) throw new Error(`${file}: <!-- open-source: ${block} --> is never closed with <!-- open-source: end -->`)
  return out.join('\n')
}

/**
 * The public repository and image addresses that nothing published may contain before open-sourcing, also
 * written with an escaped or percent-encoded slash (JSON in scripts, encoded links).
 */
export const PUBLIC_REPO_RE = /(github\.com|ghcr\.io)(\/|\\\/|%2f)cloudme-test/i

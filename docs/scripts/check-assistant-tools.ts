// The guide for AI assistants (guide/assistants.md, English and Simplified Chinese: the others are generated from it or short) names every tool the
// MCP service offers, and no other. The tools come from server/api/mcp-tools.json, which the server's build writes; without that file (the published
// copy of the docs) or with no tool in it there is nothing to compare.
import { existsSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const list = join(root, '../../server/api/mcp-tools.json')
/** The tools a page lists: its list items that begin with a name in code. */
const listed = (md: string): string[] => [...new Set([...md.matchAll(/^- `([a-z]+(?:_[a-z]+)+)`/gm)].map((m) => m[1] as string))].sort()

if (listed('- `test_dns`: a\n- `get_test` b\n- `get_test` c\n- `/mcp` d\nand `stop_test`').join() !== 'get_test,test_dns') throw new Error('check-assistant-tools: the reading of a page is wrong')
const tools = existsSync(list) ? (JSON.parse(readFileSync(list, 'utf8')) as { tools: { name: string }[] }).tools.map((t) => t.name).sort() : []
if (tools.length === 0) {
  console.log('check-assistant-tools: skipped (no list of tools here)')
  process.exit(0)
}
let bad = 0
for (const page of ['guide/assistants.md', 'zh-cn/guide/assistants.md']) {
  const there = listed(readFileSync(join(root, page), 'utf8'))
  const missing = tools.filter((t) => !there.includes(t))
  const unknown = there.filter((t) => !tools.includes(t))
  if (missing.length + unknown.length === 0) continue
  bad++
  console.error(`check-assistant-tools: ${page}: not named: ${missing.join(', ') || '-'}; no such tool: ${unknown.join(', ') || '-'}`)
}
if (bad) process.exit(1)
console.log(`check-assistant-tools: ok (${tools.length} tools)`)

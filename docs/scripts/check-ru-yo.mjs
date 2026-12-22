// Russian pages are written without ё: е throughout. Lists file:line for every ё or Ё in the Russian docs (ru/,
// the generated API reference included; for it, fix the source text and regenerate, never the generated file).
//   node scripts/check-ru-yo.mjs
// Part of `pnpm run check`; exits 1 on a hit.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')

function markdown(dir) {
  const out = []
  for (const name of readdirSync(dir).sort()) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) out.push(...markdown(p))
    else if (name.endsWith('.md')) out.push(p)
  }
  return out
}

let hits = 0
for (const file of markdown(join(root, 'ru'))) {
  readFileSync(file, 'utf8').split('\n').forEach((line, i) => {
    if (/[ёЁ]/.test(line)) {
      console.error(`${relative(root, file)}:${i + 1}: ё (write е): ${line.trim().slice(0, 120)}`)
      hits++
    }
  })
}
if (hits) console.error(`check-ru-yo: ${hits} line(s) with ё in the Russian pages`)
process.exit(hits ? 1 : 0)

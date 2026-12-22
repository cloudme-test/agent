// The docs' theme runs in Safari and iOS 15.4, the oldest the site supports: no call of ES2023's copying array methods, toSorted,
// toReversed, toSpliced and with (Safari 16), which throw a TypeError there. The site's code is held to that by its type check (the private
// repository's tsconfig.json, lib ES2022), but the docs' theme is not in that type check, and the check of the built scripts there
// (scripts/ci/es-check.sh) ignores the first three for the docs' build as well (Vue's reactive array wrappers define them): so this reads the
// theme's sources. Its own samples run first.
// Part of `pnpm run check`; exits 1 with every call.
//   node scripts/check-copy-methods.ts
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = fileURLToPath(new URL('..', import.meta.url))
const THEME = join(ROOT, '.vitepress', 'theme')
/** A call of one of the four: ".toSorted(", "?.toReversed(", ".with(" (startsWith( has no dot before "with"). */
const COPY_CALL = /\.(?:toSorted|toReversed|toSpliced|with)\s*\(/

const SAMPLES: [string, boolean][] = [
  ['const b = a.toSorted()', true], ['const b = a?.toReversed()', true], ['xs.toSpliced(0, 1)', true], ['xs.with (0, 1)', true],
  ['s.startsWith("a")', false], ['a.sort()', false], ['const withX = 1', false],
]
const wrong = SAMPLES.filter(([text, hit]) => COPY_CALL.test(text) !== hit)
if (wrong.length) {
  console.error(`check-copy-methods: the check itself is wrong on ${wrong.map(([t]) => JSON.stringify(t)).join(', ')}`)
  process.exit(1)
}

const walk = (dir: string): string[] => readdirSync(dir).flatMap((name) => {
  const p = join(dir, name)
  return statSync(p).isDirectory() ? walk(p) : [p]
})
const files = walk(THEME).filter((f) => /\.(?:[cm]?[jt]s|vue)$/.test(f))
if (!files.length) {
  console.error(`check-copy-methods: no source in ${relative(ROOT, THEME)}`)
  process.exit(1)
}
const found: string[] = []
for (const f of files) {
  readFileSync(f, 'utf8').split('\n').forEach((line, i) => {
    if (COPY_CALL.test(line)) found.push(`${relative(ROOT, f)}:${i + 1}: ${line.trim().slice(0, 120)}`)
  })
}
if (found.length) {
  console.error('check-copy-methods: toSorted, toReversed, toSpliced and with throw in Safari / iOS before 16 (the docs support 15.4):')
  for (const line of found) console.error(`  ${line}`)
  process.exit(1)
}
console.log(`check-copy-methods: ok (${files.length} files of ${relative(ROOT, THEME)}, no toSorted, toReversed, toSpliced or with)`)

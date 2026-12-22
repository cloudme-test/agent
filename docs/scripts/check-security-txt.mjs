// Fails when public/.well-known/security.txt lacks our security contact or expires within 30 days
// (RFC 9116). Part of `pnpm run check`, so CI reminds us a month ahead.
import { readFileSync } from 'node:fs'

const txt = readFileSync(new URL('../public/.well-known/security.txt', import.meta.url), 'utf8')
const fail = (msg) => { console.error('security.txt: ' + msg); process.exit(1) }
for (const want of ['Contact: mailto:security@cloud.me', 'Preferred-Languages: zh, en', 'Canonical: https://www.cloud.me/.well-known/security.txt']) {
  if (!txt.split('\n').includes(want)) fail(`lacks "${want}"`)
}
const m = txt.match(/^Expires: (\S+)$/m)
if (!m) fail('no Expires line')
const days = (Date.parse(m[1]) - Date.now()) / 86400000
if (!(days > 30)) fail(`expires in ${Math.floor(days)} days: move Expires one year ahead`)
console.log(`security.txt ok (expires in ${Math.floor(days)} days)`)

// Where the docs let Japanese break in the header's title and the footer (.vitepress/ja-phrases.mts): a table of
// texts and the break places jaPhrases gives them. A break is allowed after a particle (one of the particles of the table) before a katakana,
// a Latin letter, a digit or a kanji; after a hiragana before a katakana, unless that hiragana is the prefix お or ご (the footer's
// テストできる|プラットフォームを、 must break there); between the two parts of a listed pair of words or phrases (JA_COMPOUNDS: コミュニティ|レポート);
// before an opening bracket and after a range's wave dash between digits; and after 、。・ and closing brackets; never before a character that must
// not start a line.
// Part of `pnpm run check`; exits 1 with every case that differs.
//   node scripts/check-ja-phrases.ts
import { JA_NO_START, jaGlue, jaGlueTokens, jaMarkCell, jaPhrases, type InlineToken } from '../.vitepress/ja-phrases.mts'

/** [the text, where it breaks, written with |]. */
const CASES: [string, string][] = [
  // After a particle, before a word that starts with katakana, Latin, a digit or a kanji.
  ['Cloud.me Testのドキュメント', 'Cloud.me Testの|ドキュメント'],
  ['ノードのホスティング', 'ノードの|ホスティング'],
  ['本サービスのテスト用ボットとブロック方法', '本サービスの|テスト用ボットと|ブロック方法'],
  ['ネットワークを10か所でテスト', 'ネットワークを|10か所で|テスト'],
  ['ご利用はWi-Fiで', 'ご利用は|Wi-Fiで'],
  ['ここは3つ', 'ここは|3つ'],
  ['本を読む', '本を|読む'],
  // After 、。・ and closing brackets.
  ['お問い合わせ・苦情', 'お問い合わせ・|苦情'],
  ['複数のノードで、ネットワークをテスト。無料で公開', '複数の|ノードで、|ネットワークを|テスト。|無料で|公開'],
  ['（無料）ノード', '（無料）|ノード'],
  // A hiragana before a katakana: a break (the footer's text, テストできる|プラットフォームを、, would otherwise be one 16-character stretch)...
  ['テストできるプラットフォームを、無料で公開', 'テストできる|プラットフォームを、|無料で|公開'],
  ['お得なプラン', 'お得な|プラン'],
  ['おすすめプラン', 'おすすめ|プラン'],
  ['ごあいさつメール', 'ごあいさつ|メール'],
  // ...unless it is the prefix お or ご: お|トク and ご|メール split a prefix from its word.
  ['おトク', 'おトク'],
  ['ごメール', 'ごメール'],
  // A hiragana that is no particle breaks nothing before a Latin letter or a digit (not お|3つ, せ|API, か|3件).
  ['お3つ', 'お3つ'],
  ['お問い合わせAPIの', 'お問い合わせAPIの'],
  ['ほか3件', 'ほか3件'],
  // A word keeps its parts: katakana and kanji, kanji and okurigana.
  ['ウェブサイト速度', 'ウェブサイト速度'],
  ['ハイジャック検査', 'ハイジャック検査'],
  ['リゾルバー比較', 'リゾルバー比較'],
  // A sidebar label (docs-words.json) that once wrapped as サイト管理者向け：識別とブロ|ック.
  ['サイト管理者向け：識別とブロック', 'サイト管理者向け：識別と|ブロック'],
  // Two katakana words written together break between them only where the pair is listed (JA_COMPOUNDS): the footer's コミュニティレポート is
  // 140 px, its column on a phone 128 px (it broke as コミュニティレポー|ト).
  ['コミュニティレポート', 'コミュニティ|レポート'],
  ['コミュニティレポートの公開', 'コミュニティ|レポートの|公開'],
  ['コミュニティ・レポート', 'コミュニティ・|レポート'],
  ['コミュニティノード', 'コミュニティノード'],
  ['コミュニティとクレジット', 'コミュニティと|クレジット'],
  ['月次レポート', '月次レポート'],
  ['レポート', 'レポート'],
  // The footer's node software: ノードソフトウェア is about 126 px, the phone's column 128 px; WebKit broke it as
  // ノードソフトウェ|ア, the same case as コミュニティレポート.
  ['ノードソフトウェア', 'ノード|ソフトウェア'],
  ['ソフトウェア', 'ソフトウェア'],
  ['ノードのホスティング', 'ノードの|ホスティング'],
  // A phrase of hiragana after の: 共有リンクの|いずれにも (a particle breaks before a hiragana nowhere else; JA_COMPOUNDS lists the pair, the home page's
  // card text at 768 px had 「API、」 alone on a line without it).
  ['共有リンクのいずれにもノードの', '共有リンクの|いずれにも|ノードの'],
  // The privacy table's label: 解除した外部アカウント is wider than the column of a phone at 320 px allows.
  ['連携を解除した外部アカウント（Googleなど）のID', '連携を|解除した|外部アカウント|（Googleなど）|の|ID'],
  ['ウェブサイト、公開 API、共有リンクのいずれにもノードの IP アドレスは表示されません。', 'ウェブサイト、|公開 API、|共有リンクの|いずれにも|ノードの IP アドレスは|表示されません。'],
  ['いずれにも', 'いずれにも'],
  ['共有リンク', '共有リンク'],
  // Before an opening bracket (the browsers break there anyway: 度|（HTTP） was a break inside a table's cell), after a Latin word too, never between two opening brackets.
  ['ウェブサイト速度（HTTP）', 'ウェブサイト速度|（HTTP）'],
  ['暗号化 DNS（DoH、DoT）', '暗号化 DNS|（DoH、|DoT）'],
  ['傍受（intercepted）', '傍受|（intercepted）'],
  ['注（「重要」を参照）', '注|（「重要」|を|参照）'],
  ['（無料）ノード', '（無料）|ノード'],
  ['（（二重））', '（（二重））'],
  // After the wave dash of a range, between digits (1.0〜|1.3: the browsers break there), not elsewhere.
  ['TLS 1.0〜1.3 の', 'TLS 1.0〜|1.3 の'],
  ['1〜5回（既定は2回）', '1〜|5回|（既定は|2回）'],
  ['〜5', '〜5'],
  ['A〜B', 'A〜B'],
  // The privacy table's label that no column of 272 px (a phone at 320) holds whole: 「5分単位および1時間単位の」 is one stretch of 12 characters otherwise.
  ['監視の5分単位および1時間単位の集計', '監視の|5分単位|および|1時間単位の|集計'],
  // The label of the privacy page's second table, 「…IP アドレスから判定した所在地）」: its last stretch, 14 characters (196 px), made the table 33 px wider than a phone at 320 px (the label column
  // 229, the text column 75, in 272); the next widest stretch of that column is 161 px.
  ['IP アドレスから判定した所在地）', 'IP アドレスから|判定した所在地）'],
  ['アドレスから', 'アドレスから'],
  ['5分単位', '5分単位'],
  ['および', 'および'],
  ['アカウントの存続中およびアカウント削除後2年間', 'アカウントの|存続中および|アカウント削除後2年間'],
  // Spaces are not break places of the function (the browser breaks there).
  ['Cloud.me Test の ドキュメント', 'Cloud.me Test の ドキュメント'],
  // Nothing breaks before a character that must not start a line, whatever precedes it: ー, small kana, iteration marks, small katakana
  // extensions, the kanji repetition mark.
  ['のー', 'のー'],
  ['をァ', 'をァ'],
  ['をヽ', 'をヽ'],
  ['をヾ', 'をヾ'],
  ['とㇰ', 'とㇰ'],
  ['の々', 'の々'],
]

const failures: string[] = []
for (const [text, want] of CASES) {
  const parts = jaPhrases(text)
  if (parts.join('') !== text) failures.push(`${text}: the parts do not add up to the text (${parts.join('|')})`)
  else if (parts.join('|') !== want) failures.push(`${text}: breaks as ${parts.join('|')}, wanted ${want}`)
}

// A Latin word (or a number) and a particle that follows it after a space are bound with a no-break space: a line must not start with the particle
// ("IP / のいずれかを", the home page's line under the title at 320 px). Spaces elsewhere stay as they are.
const NB = '\u00a0'
const GLUE: [string, string][] = [
  ['ウェブサイト、ドメイン、IP のいずれかを世界各地の', `ウェブサイト、ドメイン、IP${NB}のいずれかを世界各地の`],
  ['結果は SSE でリアルタイムに', `結果は SSE${NB}でリアルタイムに`],
  ['Cloud.me Test の ドキュメント', `Cloud.me Test${NB}の ドキュメント`],
  ['CDN のテストに加え、IPv6 を確認', `CDN${NB}のテストに加え、IPv6${NB}を確認`],
  ['3 に近い', `3${NB}に近い`],
  // Not before a katakana word, a kanji, a Latin letter or a hiragana that is no particle, not after a hiragana, not two spaces.
  ['ノードの IP アドレス', 'ノードの IP アドレス'],
  ['公開 API、共有リンク', '公開 API、共有リンク'],
  ['Ping か DNS', 'Ping か DNS'],
  ['のいずれか の IP', 'のいずれか の IP'],
  ['IP  のいずれか', 'IP  のいずれか'],
  ['HTTP、Ping', 'HTTP、Ping'],
]
for (const [text, want] of GLUE) {
  const got = jaGlue(text)
  const show = (t: string): string => JSON.stringify(t.replaceAll(NB, '[nbsp]'))
  if (got !== want) failures.push(`jaGlue(${text}) = ${show(got)}, wanted ${show(want)}`)
  // Binding changes spaces only: the break places are those of the text without them.
  else if (jaPhrases(got).join('|').replaceAll(NB, ' ') !== jaPhrases(text).join('|')) failures.push(`${text}: the break places change with the no-break spaces`)
}

// The same in a page's text, which markdown-it hands over in inline tokens (config.mts binds them after the anchors and the headers are made, so the pages' ids and the
// outline keep the plain space): a text token's own spaces, and the space a text token starts with when the token before it, a code, a text, or the text inside a link, a
// strong or an emphasis that was closed, ends with a Latin letter or a digit.
const T = (type: string, content = ''): InlineToken => ({ type, content })
const TOKENS: [string, InlineToken[], string[]][] = [
  ['a text of its own', [T('text', 'ウェブサイト、IP のいずれか')], ['ウェブサイト、IP\u00a0のいずれか']],
  ['after a code', [T('code_inline', 'API'), T('text', ' の利用')], ['API', '\u00a0の利用']],
  ['after a code that ends in a digit', [T('code_inline', 'IPv6'), T('text', ' を確認')], ['IPv6', '\u00a0を確認']],
  ['after a strong', [T('strong_open'), T('text', 'SSE'), T('strong_close'), T('text', ' で配信')], ['', 'SSE', '', '\u00a0で配信']],
  ['after a link', [T('link_open'), T('text', 'Docs'), T('link_close'), T('text', ' は公開')], ['', 'Docs', '', '\u00a0は公開']],
  ['after nested closes', [T('link_open'), T('strong_open'), T('text', 'API'), T('strong_close'), T('link_close'), T('text', ' が必要')], ['', '', 'API', '', '', '\u00a0が必要']],
  ['after a text that ends in a Latin letter (two text tokens in a row)', [T('text', 'Cloud.me Test'), T('text', ' の')], ['Cloud.me Test', '\u00a0の']],
  ['after a kana: no', [T('text', 'ノード'), T('text', ' の')], ['ノード', ' の']],
  // After a code, whatever its last character: a line must not start with the particle ("CloudMeTest/ | で" was a break, 28 places in the pages).
  ['after a code that ends in punctuation', [T('code_inline', 'CloudMeTest/'), T('text', ' で動作')], ['CloudMeTest/', '\u00a0で動作']],
  ['after a code that ends in a kanji', [T('code_inline', '値'), T('text', ' の')], ['値', '\u00a0の']],
  ['after a code that ends in a kana', [T('code_inline', 'テスト'), T('text', ' を実行')], ['テスト', '\u00a0を実行']],
  ['after a link that ends in a code with punctuation', [T('link_open'), T('code_inline', '/api/v1'), T('link_close'), T('text', ' を参照')], ['', '/api/v1', '', '\u00a0を参照']],
  ['after a code, before a katakana word: no', [T('code_inline', 'a/'), T('text', ' ノード')], ['a/', ' ノード']],
  ['after a text that ends in a bracket: no', [T('text', '（IP）'), T('text', ' を確認')], ['（IP）', ' を確認']],
  ['before a katakana word: no', [T('code_inline', 'API'), T('text', ' ノード')], ['API', ' ノード']],
  ['after a soft break: no', [T('text', 'API'), T('softbreak'), T('text', ' の')], ['API', '', ' の']],
  ['after an opening: no', [T('em_open'), T('text', ' の')], ['', ' の']],
  ['the first token: no', [T('text', ' の')], [' の']],
  ['a code is left as written', [T('code_inline', 'IP の')], ['IP の']],
]
for (const [what, tokens, want] of TOKENS) {
  const copy = tokens.map((t) => ({ ...t }))
  jaGlueTokens(copy)
  const got = copy.map((t) => t.content)
  if (JSON.stringify(got) !== JSON.stringify(want)) failures.push(`jaGlueTokens, ${what}: ${JSON.stringify(got).replaceAll('\u00a0', '[nbsp]')}, wanted ${JSON.stringify(want).replaceAll('\u00a0', '[nbsp]')}`)
}

// A table cell's tokens (config.mts, markdown-it): each text token is split at jaPhrases' break places with an html_inline <wbr> between the parts, so that a word is not broken
// in the middle in a narrow first column (「トレースルー / ト」); a code, a link's marks and every other token stay as they are.
const make = (type: string, content: string): InlineToken => ({ type, content })
const W = make('html_inline', '<wbr>')
const CELLS: [string, InlineToken[], InlineToken[]][] = [
  ['a word with no break place', [T('text', 'トレースルート')], [T('text', 'トレースルート')]],
  ['a text with three parts', [T('text', '各ノードのローカルリゾルバーが返す応答')], [T('text', '各ノードの'), W, T('text', 'ローカルリゾルバーが'), W, T('text', '返す応答')]],
  ['a text with a comma', [T('text', '接続時間、最初の1バイト')], [T('text', '接続時間、'), W, T('text', '最初の'), W, T('text', '1バイト')]],
  ['a code stays', [T('code_inline', 'API の値'), T('text', 'です')], [T('code_inline', 'API の値'), T('text', 'です')]],
  ['a particle before a kanji breaks, after a code too', [T('code_inline', 'API'), T('text', 'を返す')], [T('code_inline', 'API'), T('text', 'を'), W, T('text', '返す')]],
  ['a link keeps its marks', [T('link_open'), T('text', 'ウェブサイトの速度'), T('link_close')], [T('link_open'), T('text', 'ウェブサイトの'), W, T('text', '速度'), T('link_close')]],
  ['a no-break space is no place', [T('text', 'IP\u00a0のいずれか')], [T('text', 'IP\u00a0のいずれか')]],
]
for (const [what, tokens, want] of CELLS) {
  const got = jaMarkCell(tokens.map((t) => ({ ...t })), make)
  if (JSON.stringify(got) !== JSON.stringify(want)) failures.push(`jaMarkCell, ${what}: ${JSON.stringify(got)}, wanted ${JSON.stringify(want)}`)
}

// The characters that must not start a line, one set for the generator and the audit: the iteration marks (ゝゞヽヾ), the kanji repetition
// mark (々), the small hiragana ゕゖ and the small katakana extensions (ㇰ-ㇿ) are in it as well as the small kana and ー.
const noStart = new RegExp(`[${JA_NO_START}]`, 'u')
const wanted = [...'ゕゖゝゞヽヾ々ーぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮヵヶ、。，．・：；？！」』）〕］｝〉》']
for (let c = 0x31f0; c <= 0x31ff; c++) wanted.push(String.fromCodePoint(c))
for (const ch of wanted) if (!noStart.test(ch)) failures.push(`JA_NO_START lacks ${ch} (U+${ch.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')})`)

if (failures.length) {
  console.error(`check-ja-phrases: ${failures.length} problem(s)\n  ${failures.join('\n  ')}`)
  process.exit(1)
}
console.log(`check-ja-phrases: ok (${CASES.length} texts, ${GLUE.length} bound spaces, ${TOKENS.length} token lists, ${CELLS.length} cells, ${wanted.length} line-start characters)`)

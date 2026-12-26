// Where Japanese may break in the docs' header title and footer. config.mts marks the places; scripts/check-ja-phrases.ts tests them, and the
// audit of the private repository (e2e/audit/docs-audit.spec.ts) checks the built pages with the same character sets. No imports: they load this
// file as it is.

/** The particles after which a break is allowed (before a katakana, a Latin letter, a digit or a kanji). */
export const JA_PARTICLES = 'でをにはがとのもへや'
/** The prefixes (お, ご) that stay with the katakana word after them: no break between them (お|トク); any other hiragana may break before a katakana. */
export const JA_PREFIXES = 'おご'
/** Punctuation and closing brackets after which a break is allowed. */
export const JA_STOP = '、。・」』）〕］｝〉》'
/** Opening brackets before which a break is allowed (the browsers break there anyway, so the place is declared: 度|（HTTP）, DNS|（DoH、DoT）). */
export const JA_OPEN = '（「『〔［｛〈《'
/** The wave dashes of a range (1.0〜1.3): a break is allowed after one that stands between two digits, before the second (the browsers break there anyway). */
export const JA_RANGE = '〜～'
/**
 * Words and phrases written together that may break between two of their parts, [the part before the break, the part after]. Nothing in a text
 * tells where one katakana word ends and the next begins, and a particle breaks before a hiragana word nowhere else, so what is too wide for a
 * narrow column is listed here, one pair at a time:
 *  - コミュニティ|レポート: 140 px, the footer's column at 320 px is 128; it broke as コミュニティレポー|ト;
 *  - ノード|ソフトウェア: the footer's node software, about 126 px in that 128 px column, whole in Chromium; WebKit broke it
 *    as ノードソフトウェ|ア (the same case as コミュニティレポート);
 *  - 共有リンクの|いずれにも: 11 characters, 154 px, in a card of 163 px; 「API、」 stood alone on the line before it;
 *  - 単位|および and および|1時間: the privacy table's label 「5分単位および1時間単位の集計」 was one stretch of 12 characters, which no column
 *    of 272 px (a phone at 320 px) holds;
 *  - アドレスから|判定した: the next table's label ended in one stretch of 14;
 *  - 解除した|Google: the same page's 「連携を解除したGoogleアカウントのID」, one stretch of about 13 since the names in Latin letters are written without a space.
 * jaPhrases breaks a text wherever the two parts meet; the audit (e2e/audit/docs-audit.spec.ts) takes the same list, so the generator and the
 * audit cannot differ. What does not fit a narrow column is added here: the audit measures the footer, the sidebar's labels, the pager, the home
 * page and the tables' first cells strict at every width and fails on it.
 */
export const JA_COMPOUNDS: [string, string][] = [['コミュニティ', 'レポート'], ['ノード', 'ソフトウェア'], ['共有リンクの', 'いずれにも'], ['単位', 'および'], ['および', '1時間'], ['アドレスから', '判定した'], ['解除した', 'Google']]
/**
 * What must not start a line (JIS X 4051's line-start prohibitions): punctuation, closing brackets, the prolonged sound mark ー, the small
 * kana (ゕゖ and the katakana phonetic extensions ㇰ-ㇿ included) and the iteration marks ゝゞヽヾ々. The body of a character class; the
 * audit (e2e/audit/docs-audit.spec.ts) takes its rule from this same string, so the generator and the audit cannot differ.
 */
export const JA_NO_START = '、。，．・：；？！」』）〕］｝〉》ーぁぃぅぇぉっゃゅょゎゕゖァィゥェォッャュョヮヵヶㇰ-ㇿゝゞヽヾ々'

/**
 * Where Japanese may break: after a particle, one of で を に は が と の も へ や, before a word that starts with a
 * katakana, a Latin letter, a digit or a kanji; after any other hiragana before a katakana (テストできる | プラットフォームを、:
 * the footer's text was one 16-character stretch without it), except after the prefixes お and ご (お|トク splits a prefix from its word); and
 * after 、。・ or a closing bracket; before an opening bracket (not between two of them); after the wave dash of a range between two digits (1.0〜|1.3); and between the two parts of a listed pair of words or phrases (JA_COMPOUNDS). Nowhere else (spaces break as
 * in any language): not after a hiragana that is no particle before a Latin letter, a digit or a kanji, so お|3つ and ほか|3件 stay whole, and
 * a word keeps its kanji prefix and suffix and its okurigana
 * (本サービスの | テスト用ボットと | ブロック方法, ウェブサイト速度, お問い合わせ・ | 苦情). No break puts a character of JA_NO_START (punctuation,
 * a closing bracket, a small kana, ー, an iteration mark) at a line's start (an opening bracket is never a break place's left side). The
 * header's title and the footer set Japanese with word-break: keep-all and these places as <wbr>, so that every engine breaks it alike
 * (word-break: auto-phrase is Chromium's only); a stretch wider than its line still breaks (overflow-wrap: break-word).
 */
export function jaPhrases(text: string): string[] {
  const hira = /\p{Script=Hiragana}/u
  const kata = /[\p{Script=Katakana}ー]/u
  const kanji = /\p{Script=Han}/u
  const latin = /[\p{Script=Latin}\p{N}]/u
  const particle = new RegExp(`[${JA_PARTICLES}]`, 'u')
  const prefix = new RegExp(`[${JA_PREFIXES}]`, 'u')
  const stop = new RegExp(`[${JA_STOP}]`, 'u')
  const open = new RegExp(`[${JA_OPEN}]`, 'u')
  const range = new RegExp(`[${JA_RANGE}]`, 'u')
  const digit = /\p{N}/u
  const noStart = new RegExp(`[${JA_NO_START}]`, 'u')
  const chars = [...text]
  // The places where the two parts of a listed pair meet (JA_COMPOUNDS), as indexes of chars.
  const pairs = new Set<number>()
  for (const [before, after] of JA_COMPOUNDS) {
    const pair = [...before, ...after]
    for (let i = 0; i + pair.length <= chars.length; i++) if (pair.every((c, k) => chars[i + k] === c)) pairs.add(i + [...before].length)
  }
  const parts: string[] = []
  let cur = ''
  chars.forEach((ch, i) => {
    const prev = chars[i - 1]
    const cut = cur !== '' && prev !== undefined && !/\s/.test(ch) && !/\s/.test(prev) && !noStart.test(ch) &&
      (pairs.has(i) || stop.test(prev) || (open.test(ch) && !open.test(prev)) || (range.test(prev) && digit.test(ch) && digit.test(chars[i - 2] ?? '')) || (particle.test(prev) && (kata.test(ch) || latin.test(ch) || kanji.test(ch))) || (hira.test(prev) && !prefix.test(prev) && kata.test(ch)))
    if (cut) {
      parts.push(cur)
      cur = ''
    }
    cur += ch
  })
  if (cur) parts.push(cur)
  return parts
}

/**
 * A Latin word or a number, one space and a particle (one of JA_PARTICLES) are bound with a no-break space (U+00A0): the space is a place where the
 * browser breaks, and a line that starts with the particle ("IP / のいずれかを", the home page's line under the title at 320 px) is no Japanese
 * line. Only spaces change; jaPhrases gives the same break places for the bound text (U+00A0 is white space for it, as a space is). A space
 * before a katakana word, a kanji or a hiragana that is no particle stays a space (there the line may start with the word).
 */
export function jaGlue(text: string): string {
  return text.replace(new RegExp(`([\\p{Script=Latin}\\p{N}]) (?=[${JA_PARTICLES}])`, 'gu'), '$1\u00a0')
}

/** A markdown-it inline token as jaGlueTokens reads it (the parts of markdown-it's Token that it needs). */
export interface InlineToken { type: string; content: string }

/**
 * The no-break spaces of jaGlue in the inline tokens markdown-it makes of a page: a text token's own spaces (jaGlue), and the space a text token starts with when the token
 * before it is a code (whatever its last character: "CloudMeTest/ | で" was a break), or a text that ends with a Latin letter or a digit; what a link, a strong or an emphasis
 * that was closed ended with counts as that token (its close is skipped, the last text or code inside is read). Nothing after a soft or a hard break, an opening, an image or html,
 * and nothing at the first token. The tokens are changed where they are; the content of a code is not touched (only text tokens are).
 */
export function jaGlueTokens(tokens: InlineToken[]): void {
  const latin = /[\p{Script=Latin}\p{N}]$/u
  const particleAfterSpace = new RegExp(`^ (?=[${JA_PARTICLES}])`, 'u')
  tokens.forEach((token, i) => {
    if (token.type !== 'text') return
    token.content = jaGlue(token.content)
    if (!particleAfterSpace.test(token.content)) return
    for (let j = i - 1; j >= 0; j--) {
      const before = tokens[j]!
      if (before.type.endsWith('_close')) continue
      if (before.type === 'code_inline' || (before.type === 'text' && latin.test(before.content))) token.content = `\u00a0${token.content.slice(1)}`
      return
    }
  })
}

/**
 * A table cell's inline tokens with the break places of jaPhrases: each text token is split where jaPhrases says and an html_inline token "<wbr>" put between the parts, so that a
 * word is not broken in the middle in a narrow column (「トレースルー / ト」; keep-all in custom.css keeps the rest whole). Every other token (a code, a link's marks...) stays as it is;
 * a text with no place stays one token. `make` makes a token of a type and a content (markdown-it's Token in config.mts); the first part is the token itself.
 */
export function jaMarkCell(tokens: InlineToken[], make: (type: string, content: string) => InlineToken): InlineToken[] {
  return tokens.flatMap((token) => {
    if (token.type !== 'text') return [token]
    const parts = jaPhrases(token.content)
    if (parts.length < 2) return [token]
    token.content = parts[0]!
    return [token, ...parts.slice(1).flatMap((part) => [make('html_inline', '<wbr>'), make('text', part)])]
  })
}

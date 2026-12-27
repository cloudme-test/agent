// How a text becomes the words of the docs' search. MiniSearch, the library behind VitePress's local search, splits at spaces and punctuation;
// Chinese and Japanese write a whole clause without either, so a clause became one word of the index and only its beginning could be found
// (安装令牌 was found nowhere). Here such a run of characters is cut into its pairs of neighbours (安装令牌: 安装 装令 令牌), in the index and in the query
// alike; a Latin word beside it is a word of its own (DNS服务器: DNS 服务 务器). Every other language keeps MiniSearch's words exactly.
// One character typed alone finds the words that begin with it. The last character of every run as a word of its own, for the rest of them, was 7 of the
// Chinese index's 95 KB.
// Pairs and not a dictionary's words: the index is made by Node and read by every browser, whose dictionaries (Intl.Segmenter) differ.
//
// Used when the index is built (config.mts), by the search box (theme/minisearch.ts) and by scripts/check-search.ts. No imports.

/** MiniSearch's own separators: white space, line ends and punctuation. */
const SEPARATORS = /[\n\r\p{Z}\p{P}]+/u
/** A run of Chinese or Japanese characters; ー, the prolonged sound mark, belongs to no script of its own. */
const RUN = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}ー]+/gu

/** Whether a text has a Chinese or Japanese character. */
export const hasRun = (text: string): boolean => /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/u.test(text)

/** The words of a text, a page's or what the reader types: of a run its pairs, or the character when it stands alone. */
export function searchWords(text: string): string[] {
  return text.split(SEPARATORS).flatMap((word) => {
    if (!hasRun(word)) return [word]
    const out: string[] = []
    let end = 0
    for (const m of word.matchAll(RUN)) {
      if (m.index > end) out.push(word.slice(end, m.index))
      const run = [...m[0]]
      out.push(...(run.length > 1 ? run.slice(1).map((ch, i) => run[i]! + ch) : run))
      end = m.index + m[0].length
    }
    if (end < word.length) out.push(word.slice(end))
    return out
  })
}

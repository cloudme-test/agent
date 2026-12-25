// How a text becomes the words of the docs' search. MiniSearch, the library behind VitePress's local search, splits at spaces and punctuation;
// Chinese and Japanese write a whole clause without either, so a clause became one word of the index and only its beginning could be found
// (安装令牌 was found nowhere). Here such a run of characters is cut into its pairs of neighbours (安装令牌: 安装 装令 令牌), in the index and in the query
// alike; a Latin word beside it is a word of its own (DNS服务器: DNS 服务 务器). Every other language keeps MiniSearch's words exactly.
// Pairs and not a dictionary's words: the index is made by Node and read by every browser, whose dictionaries (Intl.Segmenter) differ.
//
// Used when the index is built (config.mts), by the search box (theme/minisearch.ts) and by scripts/check-search.ts. No imports.

/** MiniSearch's own separators: white space, line ends and punctuation. */
const SEPARATORS = /[\n\r\p{Z}\p{P}]+/u
/** A run of Chinese or Japanese characters; ー, the prolonged sound mark, belongs to no script of its own. */
const RUN = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}ー]+/gu

/** Whether a text has a Chinese or Japanese character. */
export const hasRun = (text: string): boolean => /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/u.test(text)

function split(text: string, pairs: (run: string[]) => string[]): string[] {
  return text.split(SEPARATORS).flatMap((word) => {
    if (!hasRun(word)) return [word]
    const out: string[] = []
    let end = 0
    for (const m of word.matchAll(RUN)) {
      if (m.index > end) out.push(word.slice(end, m.index))
      out.push(...pairs([...m[0]]))
      end = m.index + m[0].length
    }
    if (end < word.length) out.push(word.slice(end))
    return out
  })
}

const pairsOf = (run: string[]): string[] => run.slice(1).map((ch, i) => run[i]! + ch)

/** The words of a page's text: the pairs of a run and its last character, so that every character starts a word and one alone is found (the search matches beginnings). */
export const indexWords = (text: string): string[] => split(text, (run) => [...pairsOf(run), run[run.length - 1]!])
/** The words of what the reader types: the pairs, or the character when it stands alone. */
export const queryWords = (text: string): string[] => split(text, (run) => (run.length > 1 ? pairsOf(run) : run))

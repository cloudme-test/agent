// What VitePress's search box gets when it imports MiniSearch (config.mts, cmt-search-words): the library, with the words of search-words.ts.
// A module of the theme, because functions in VitePress's own search options reach the browser as text and are made with `new Function` there,
// which the docs' Content-Security-Policy (script-src 'self' and the hashes of the inline scripts) refuses.
import MiniSearch, { type Options, type Query, type SearchOptions, type SearchResult } from 'minisearch'
import { hasRun, indexWords, queryWords } from '../search-words.ts'

export type { SearchResult }

export default {
  /** The built index, ready to be searched. The box calls this and the result's `search`, nothing else. */
  loadJSON<T>(json: string, options: Options<T>): MiniSearch<T> {
    const index = MiniSearch.loadJSON<T>(json, { ...options, tokenize: indexWords, searchOptions: { ...options.searchOptions, tokenize: queryWords } })
    const search = index.search.bind(index)
    // Chinese and Japanese: the sections that have every pair of the query, which is what a word is; only when there is none, those that have some of them.
    index.search = (query: Query, more: SearchOptions = {}) => {
      if (typeof query !== 'string' || !hasRun(query)) return search(query, more)
      const all = search(query, { ...more, combineWith: 'AND' })
      return all.length ? all : search(query, more)
    }
    return index
  },
}

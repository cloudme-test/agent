# Cloud.me Test documentation

VitePress site published at https://www.cloud.me/docs/ (Apache-2.0, like the agent).

- English is the default language, at the root of the site (`/docs/…`); every other language is under its own prefix:
  `zh-cn/` (`/docs/zh-cn/…`), `zh-tw/`, `ja/`, `ko/`, `es/`, `ru/` and `pt-br/`. Edit the pages of every language but
  Traditional Chinese, which is generated from the Simplified Chinese pages. The list of languages comes from
  `.vitepress/locales.gen.mts` (generated in the private repository from the site's language registry, never edited by
  hand); the sidebar lists its groups and pages in `.vitepress/pages.mts` and takes their labels in each language from
  `.vitepress/docs-words.json`.
  Every page names its language versions (hreflang, x-default = English) and the build writes `sitemap.xml`;
  `pnpm run check:dist` checks both in the build output (`scripts/check-i18n-dist.ts`).
- `zh-tw/` and the API reference of every language (`api/reference.md`, which lists the operations, and a page for each group of them: `api/tests.md`,
  `nodes`, `monitors`, `account`, `community`) are generated: run `pnpm run gen` and commit the result. The
  maintainers' CI fails when they are out of date. `gen` needs the private repository: it copies `server/api/openapi.yaml` over
  `api/openapi.yaml` (the public mirror has no `server/` and keeps its copy), generates the API reference pages from it,
  and generates the Traditional Chinese pages from `zh-cn/` with the glossary of `ui/i18n` (it also deletes generated
  `zh-tw/` pages whose Simplified source is gone; links to the Simplified Chinese site, `https://www.cloud.me/zh-cn/…`,
  become links to the Traditional Chinese one). `pnpm run check` runs in the public
  repository too (Node 24.15 or later runs its TypeScript files directly); there it skips the comparisons with files only the
  private repository has, and says so. In the private repository it fails when `api/openapi.yaml` differs from
  `server/api/openapi.yaml`, when a generated page is out of date, or when a generated `zh-tw/` page has no source any more.
- `.vitepress/docs-words.json` holds the docs' own interface words (title, description, sidebar labels, search, accessible names). Edit
  the English, Simplified Chinese and other languages by hand; its zh-TW is generated from zh-CN by `pnpm run gen` (`scripts/zhtw.ts`, the
  same conversion as the zh-TW pages) and `pnpm run check` fails when it is out of date, so never edit zh-TW there.
- The API reference has only what an API key can call. `scripts/api-words.json` has the groups, their order and every operation's title in each language;
  the texts of parameters and fields and the examples are the specification's. `pnpm run gen` and `pnpm run check` fail when an operation has no group or
  no title, or its answer no example. The search has the operations by title and path (`config.mts`), not their fields.
- Docs-only Traditional Chinese wording fixes (applied after the shared glossary) are in `scripts/zh-tw-docs.json` (`phrases` for the pages and the
  words, `words` for the words only); after changing it run `pnpm run gen`, because the generated pages and words depend on it.
- `pnpm run check` also runs three checks of the theme's text and its pages' texts. `scripts/check-ja-phrases.ts` tests `.vitepress/ja-phrases.mts`, the
  places where Japanese may break in the title, the footer, the sidebar's labels and the pager (after a particle, after punctuation, between
  a hiragana and a katakana but not after the prefixes お and ご, between the two parts of the pairs of words and phrases listed in `JA_COMPOUNDS`
  such as コミュニティ|レポート or 共有リンクの|いずれにも (a compound or a phrase too wide for a narrow column is added there one by one: the audit
  fails on it), never before a character that cannot start a line; and `jaGlue` binds a Latin word and the particle after it with a no-break
  space, so that no line starts with the particle); the audit, a browser test of the built pages in the private
  repository (`e2e/audit/docs-audit.spec.ts`), takes its character sets from the same file. `scripts/check-overflow-wrap.ts` keeps `overflow-wrap: anywhere`
  (and `word-wrap: anywhere`, `word-break: break-all` / `break-word`, `line-break: anywhere`, or a `var()` in any of them) out of the theme's
  styles, which are under `.vitepress/` and `public/`: plain text takes `overflow-wrap: break-word`, and `anywhere` is allowed only on the
  selectors listed in the script's `ALLOWED` (long strings such as URLs, hashes and ids; none yet). `scripts/check-home-plain.ts` keeps the
  frontmatter of the home pages plain text (no `<`, no character reference under `hero` or `features`): VitePress sets those texts with v-html, and
  `config.mts` escapes the Japanese ones to put its break places in.
- `pnpm run check` also runs `scripts/check-install-code.ts`: the code blocks of every `nodes/install.md` must equal the
  English page's, the token placeholder of the Chinese pages read as `YOUR_TOKEN`, and every way to install must have its four
  steps (install, check, remove the token, uninstall). The packaging test of the Podman install runs the English page's two
  Quadlet units, so every language shows what was tested; change the code on the English page first, then copy it.
- The headings of the pages for hosts (`nodes/`) have fixed ids in braces, the same in every language: the site and others link
  to them. `scripts/check-anchors.ts` compares them. When an id changes, its old name goes into `.vitepress/old-ids.mts`, which
  keeps the links to it working; nothing is ever taken out there.
- The docs call the site's tools and pages what the site calls them: `scripts/check-names.ts` compares the table of tools, the
  sidebar and the pages for hosts with the names in `.vitepress/site.gen.mts`.
- Every page is also published as Markdown, for programs that read the docs: `/docs/guide/tools` and `/docs/guide/tools.md` (a folder's page is its
  `index.md`), named in the page's head. The build writes them and `llms.txt`, the list of the English pages with a line about each
  (`.vitepress/markdown-pages.mts`): the sources without the marks and front matter that only the build needs, their links made absolute. A new page needs its
  line in `ABOUT` there, or the build stops. `scripts/check-markdown.ts` tests the rules on examples and, with a build, every file and link.
- What is not open to everybody yet has a switch in `.vitepress/switches.mts`. While it is off, its page is in no build, no sidebar and not in `llms.txt`,
  and the passages about it on other pages are left out: they stand in blocks like the ones below, `<!-- assistants: on -->` … `<!-- assistants: end -->`; a
  single line, such as a row of a table, has `<!-- assistants: on -->` or `<!-- assistants: off -->` at its end. To open it, set the switch to true, run
  `pnpm run gen` and commit what it writes, then build and publish. The guide for AI assistants (`guide/assistants.md`) is such a page.
  `scripts/check-assistant-tools.ts` compares the tools it names with those the service offers (`server/api/mcp-tools.json`).
- The search has the pages' text without their blocks of code (`config.mts`): the index is fetched when the search is first opened, and
  `scripts/check-search.ts` limits its size.
- It splits Chinese and Japanese into pairs of characters, in the index and in what the reader types
  (`.vitepress/search-words.ts`); every other language has MiniSearch's own words. The index gets them in `config.mts`, the search
  box through `.vitepress/theme/minisearch.ts`: functions in VitePress's own search options would reach the browser through
  `new Function`, which the `Content-Security-Policy` refuses. `scripts/check-search.ts` looks for everyday words in the built
  indexes with the module the box runs, and prints the size of each index.
- Text that depends on whether the agent is open source yet goes into blocks, each marker on a line of its own:
  `<!-- open-source: on -->` … `<!-- open-source: end -->` (only once it is) and `<!-- open-source: off -->` …
  `<!-- open-source: end -->` (only until then). The switch is `.vitepress/open-source.mts`; while it is off,
  `pnpm run check:dist` fails when the built site names the GitHub repository or the GHCR image.
- The API check has such a switch too (`api-check`). While it is off, `scripts/gen-api.mjs` also makes the reference without it (`scripts/api-check-spec.mjs`
  lists what goes, and stops when the specification has changed there). `scripts/check-api-check.ts` reads the pages in both states and the build in the one it
  has, and compares the guide's numbers with the service's.
- Build with `pnpm install --ignore-workspace --frozen-lockfile && pnpm run build`; the site is in `.vitepress/dist`.
  `metaChunk: true` keeps the site data in a JS chunk, so the only inline scripts left in every page are the two small
  ones VitePress's default theme adds (ids `check-dark-mode` and `check-mac-os`) and the start script for the theme (id `cmt-theme`:
  `.vitepress/theme-boot.gen.mts`, generated from the site's own by `scripts/gen-site.ts`; the docs have the theme the reader chose on the site).
  A `Content-Security-Policy` with `script-src 'self'` must list their hashes, and nothing in the site may need `'unsafe-eval'`; after a VitePress upgrade list the inline scripts of the built pages again
  (`grep -o '<script[^>]*>[^<]*</script>' .vitepress/dist/index.html`). The maintainers' deployment repository compares
  the built pages with the list its edge serves, and fails when they differ.

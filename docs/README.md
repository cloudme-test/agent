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
- `zh-tw/` and the `api/reference.md` of every language are generated: run `pnpm run gen` and commit the result. The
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
- `pnpm run check` also runs `scripts/check-install-code.ts`: the code blocks inside the open-source blocks of every
  `nodes/install.md` (the Docker, Docker Compose and Podman instructions) must equal the English page's, the token placeholder
  of the Chinese pages read as `YOUR_TOKEN`. The packaging test of the Podman install runs the English page's two Quadlet
  units, so every language shows what was tested; change the code on the English page first, then copy it.
- Text that depends on whether the agent is open source yet goes into blocks, each marker on a line of its own:
  `<!-- open-source: on -->` … `<!-- open-source: end -->` (only once it is) and `<!-- open-source: off -->` …
  `<!-- open-source: end -->` (only until then). The switch is `.vitepress/open-source.mts`; while it is off,
  `pnpm run check:dist` fails when the built site names the GitHub repository or the GHCR image.
- Build with `pnpm install --ignore-workspace --frozen-lockfile && pnpm run build`; the site is in `.vitepress/dist`.
  `metaChunk: true` keeps the site data in a JS chunk, so the only inline scripts left in every page are the two small
  ones VitePress's default theme adds (ids `check-dark-mode` and `check-mac-os`). A `Content-Security-Policy` with
  `script-src 'self'` must list their hashes; after a VitePress upgrade list the inline scripts of the built pages again
  (`grep -o '<script[^>]*>[^<]*</script>' .vitepress/dist/index.html`). The maintainers' deployment repository compares
  the built pages with the list its edge serves, and fails when they differ.

<script setup lang="ts">
// The docs' footer, laid out as the site's: the brand with its line on the left, four groups of
// links on the right, the copyright and the legal links across the bottom; on a phone the brand on top, the groups in two columns, the
// bottom row centred. Its words and links are the site's (site.gen.mts, from ui/locales), by way of the theme config (config.mts
// siteFooter), which marks where Japanese may break. Rendered at build time: no inline script (the edge's CSP for /docs/ allows only the
// default theme's).
import { computed, h, type FunctionalComponent } from 'vue'
import { useData, withBase } from 'vitepress'
import { useSidebar } from 'vitepress/theme'
import type { DocsThemeConfig } from '../config.mts'

const { theme } = useData<DocsThemeConfig>()
const { hasSidebar } = useSidebar()
const w = computed(() => theme.value.siteFooter)
const year = String(new Date().getFullYear())
const to = (href: string) => (href.startsWith('/') ? withBase(href) : href)
// The site's pages are on the docs' own origin in production (https://www.cloud.me and .../docs/): VitePress's router takes a same-origin
// link with no target and no extension for a page of the docs and shows the docs' home or 404. target="_self" leaves such a
// link to the browser, as the header's (config.mts SAME_TAB); the docs' own links (/api/) stay with the router. The repository is another
// site and opens in a new tab, as it does from the site's footer.
const foreign = (href: string) => href === theme.value.siteFooter?.repo
const target = (href: string) => (foreign(href) ? '_blank' : href.startsWith('https://') ? '_self' : undefined)
/** A text with <wbr> where config.mts marked a break place (U+200B, Japanese: jaPhrases), and no other mark left in it. */
const Words: FunctionalComponent<{ text: string }> = (props) => props.text.split('\u200b').flatMap((part, i) => (i ? [h('wbr'), part] : [part]))
</script>

<template>
  <footer v-if="w" class="cmt-foot" :class="{ 'has-sidebar': hasSidebar }" data-testid="docs-footer">
    <div class="cmt-foot-in">
      <div class="cmt-foot-top">
        <div class="cmt-foot-brand">
          <a class="cmt-foot-logo" :href="w.home" target="_self"><img :src="withBase('/logo.svg')" alt="" width="24" height="24"><span>{{ w.name }}</span></a>
          <p class="cmt-foot-tagline"><Words :text="w.tagline" /></p>
        </div>
        <div class="cmt-foot-groups">
          <section v-for="g in w.groups" :key="g.title" class="cmt-foot-group">
            <h2><Words :text="g.title" /></h2>
            <ul><li v-for="l in g.links" :key="l.href"><a :href="to(l.href)" :target="target(l.href)" :rel="foreign(l.href) ? 'noopener noreferrer' : undefined"><Words :text="l.text" /></a></li></ul>
          </section>
        </div>
      </div>
      <div class="cmt-foot-bottom">
        <p><Words :text="w.copyright.replace('{year}', year)" /></p>
        <ul class="cmt-foot-legal"><li v-for="l in w.legal" :key="l.href"><a :href="l.href" target="_self"><Words :text="l.text" /></a></li></ul>
      </div>
    </div>
  </footer>
</template>

<style>
.cmt-foot { position: relative; padding: var(--space-48) var(--space-24) var(--space-32); border-top: 1px solid var(--vp-c-divider); background: var(--vp-c-bg); }
/* Whole words: the strict rules for what may not start a line (small kana, ー, closing punctuation); Korean, which
   spaces its words, and Japanese broken only between words (keep-all), Japanese at the places config.mts marks with <wbr> (jaPhrases), the
   same in every engine; a word wider than its line still breaks rather than overflow (overflow-wrap: break-word: plain text, scripts/
   check-overflow-wrap.ts keeps anywhere for long strings). */
.cmt-foot { line-break: strict; overflow-wrap: break-word; }
.cmt-foot:lang(ko), .cmt-foot:lang(ja) { word-break: keep-all; }
/* VitePress's sidebar is fixed beside the content from 960 px and wider from 1440 px: the footer starts where the content does. */
@media (min-width: 960px) { .cmt-foot.has-sidebar { padding-left: calc(var(--vp-sidebar-width) + var(--space-32)); } }
@media (min-width: 1440px) { .cmt-foot.has-sidebar { padding-left: calc((100vw - var(--vp-layout-max-width)) / 2 + var(--vp-sidebar-width) + var(--space-32)); } }
.cmt-foot-in { max-width: 1200px; margin: 0 auto; }
/* The layout's steps are the site's spacing scale (brand.gen.css, from tokens.css); the breakpoints are the design's 768 and 1280 (tokens.ts
   BREAKPOINTS: media queries take no variable). */
.cmt-foot-top { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--space-32); }
.cmt-foot-groups { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-24) var(--space-16); }
/* The tools, by far the longest group, across both columns with their links in two (as the site's on a phone), while the groups are two and two. */
@media (max-width: 1279px) {
  .cmt-foot-group:first-child { grid-column: 1 / -1; }
  .cmt-foot-group:first-child ul { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-8) var(--space-16); }
  .cmt-foot-groups .cmt-foot-group:first-child li { margin-top: 0; }
}
@media (min-width: 768px) {
  .cmt-foot-top { grid-template-columns: minmax(0, 1fr) minmax(0, 2fr); gap: var(--space-48); }
  .cmt-foot-groups { column-gap: var(--space-24); }
}
/* From 1280 px the brand and the four groups in one row, as the site's footer (the site's brand is 4 of 12 columns and
   each group 2: the brand one third here too), beside the sidebar as without it. No column is narrower than its longest unbreakable stretch
   (min-content: support@cloud.me about 125 px, the Japanese brand 140; ノードソフトウェア breaks as ノード|ソフトウェア, JA_COMPOUNDS), so
   nothing breaks in a word or sticks out; the rest is shared. Beside the sidebar at 1280 px the groups are about 133 px each, without it 174.
   Why from 1280 and not 1024: beside the sidebar at 1024 px the footer has 696 px, and one row needs (brand + 48 +
   the four groups' least widths + 3 x 24, measured in Chromium) en 562, zh-CN and zh-TW 411, ja 665 (707 before the
   ノード|ソフトウェア break), ko 551, es 648, ru 682, pt-BR 649. Russian would keep only 14 px; WebKit draws the words a little wider, and
   another language or a longer text would not fit. So 2 x 2 up to 1279 px (768 and 1024 px alike), as on a phone with the design's 16 px
   gutter (128 px at 320 px). */
@media (min-width: 1280px) {
  .cmt-foot-top { grid-template-columns: minmax(min-content, 1fr) minmax(min-content, 2fr); }
  .cmt-foot-groups { grid-template-columns: repeat(4, minmax(min-content, 1fr)); }
}
.cmt-foot-logo { display: inline-flex; align-items: center; gap: var(--space-8); font-size: 16px; line-height: 24px; font-weight: 600; color: var(--vp-c-text-1); text-decoration: none; }
.cmt-foot-tagline { margin: var(--space-12) 0 0; font-size: 14px; line-height: 20px; color: var(--vp-c-text-2); }
/* The group titles as the site's footer (its type scale: 14/20, 500 and not 600, which belongs to 16 px and up): --ink, a step darker than the links' --ink-2
   (VitePress's --vp-c-text-1 and -2: brand.gen.css). */
.cmt-foot-group h2 { margin: 0 0 var(--space-12); padding: 0; border: 0; font-size: 14px; line-height: 20px; font-weight: 500; letter-spacing: 0; color: var(--vp-c-text-1); }
.cmt-foot-group ul, .cmt-foot-legal { margin: 0; padding: 0; list-style: none; }
.cmt-foot-group li + li { margin-top: var(--space-8); }
.cmt-foot-group a, .cmt-foot-legal a { font-size: 14px; line-height: 20px; color: var(--vp-c-text-2); text-decoration: none; overflow-wrap: break-word; }
.cmt-foot-group a:hover, .cmt-foot-legal a:hover { color: var(--vp-c-brand-1); }
.cmt-foot-bottom { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--space-8) var(--space-24); margin-top: var(--space-32); padding-top: var(--space-24);
  border-top: 1px solid var(--vp-c-divider); font-size: 13px; line-height: 20px; color: var(--vp-c-text-2); }
.cmt-foot-bottom p { margin: 0; }
.cmt-foot-legal { display: flex; flex-wrap: wrap; gap: var(--space-4) var(--space-16); }
@media (max-width: 767px) {
  .cmt-foot-bottom { flex-direction: column; text-align: center; }
  .cmt-foot-legal { justify-content: center; }
}
</style>

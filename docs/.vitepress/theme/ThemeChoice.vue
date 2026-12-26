<script setup lang="ts">
// The switch of the theme, in the places of VitePress's own (config.mts puts it there): in the header, in its "…" menu, in the phone's menu. Three
// radio buttons drawn as three marks. The chosen one is marked by <html data-theme-pref>, which the start script sets before the page is drawn, so
// the mark does not move when the page's scripts have run.
import { computed, useId } from 'vue'
import { useData } from 'vitepress'
import type { DocsThemeConfig } from '../config.mts'
import { CHOICES, choice, choose } from './theme-choice.ts'

const { theme } = useData<DocsThemeConfig>()
const names = computed(() => theme.value.themeNames)
const group = useId()
/** The half-dark disc is the site's own mark for the theme. */
const MARKS = {
  auto: 'M8 1.75a6.25 6.25 0 1 0 0 12.5a6.25 6.25 0 1 0 0-12.5z',
  'b-light': 'M8 5a3 3 0 1 0 0 6a3 3 0 1 0 0-6zM8 1.5v1M8 13.5v1M1.5 8h1M13.5 8h1M3.4 3.4l.7.7M11.9 11.9l.7.7M3.4 12.6l.7-.7M11.9 4.1l.7-.7',
  'b-dark': 'M13.25 9.75A5.75 5.75 0 0 1 6.25 2.75a5.75 5.75 0 1 0 7 7z',
} as const
</script>

<template>
  <span v-if="names" class="cmt-themes" role="radiogroup" :aria-label="names.label" data-testid="docs-theme">
    <label v-for="c in CHOICES" :key="c" :data-choice="c" :title="names[c]">
      <input type="radio" :name="group" :value="c" :checked="choice === c" :aria-label="names[c]" @change="choose(c)">
      <svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true"><path :d="MARKS[c]" /><path v-if="c === 'auto'" class="cmt-themes-half" d="M8 1.75a6.25 6.25 0 0 1 0 12.5Z" /></svg>
    </label>
  </span>
</template>

<style>
.cmt-themes { display: inline-flex; flex: none; padding: 1px; border: 1px solid var(--vp-c-divider); border-radius: 8px; }
.cmt-themes label { position: relative; display: grid; place-items: center; width: 28px; height: 28px; border-radius: 6px; color: var(--vp-c-text-2); cursor: pointer; }
.cmt-themes label:hover { color: var(--vp-c-text-1); }
/* The radio button lies over its mark, transparent: what is pressed and focused is the button. */
.cmt-themes input { position: absolute; inset: 0; width: 100%; height: 100%; margin: 0; opacity: 0; cursor: pointer; }
.cmt-themes svg { fill: none; stroke: currentColor; stroke-width: 1.5; stroke-linecap: round; stroke-linejoin: round; }
.cmt-themes .cmt-themes-half { fill: currentColor; stroke: none; }
html[data-theme-pref="auto"] .cmt-themes [data-choice="auto"], html[data-theme-pref="b-light"] .cmt-themes [data-choice="b-light"],
html[data-theme-pref="b-dark"] .cmt-themes [data-choice="b-dark"] { background: var(--vp-c-brand-soft); color: var(--vp-c-brand-1); }
.cmt-themes input:focus-visible + svg { outline: 2px solid var(--vp-c-brand-1); outline-offset: 4px; border-radius: 2px; }
@media (pointer: coarse) { .cmt-themes label { width: 40px; height: 40px; } }
/* Forced colours drop the tint: the chosen one has a line there. */
@media (forced-colors: active) { .cmt-themes label:has(input:checked) { outline: 1px solid; outline-offset: -2px; } }
</style>

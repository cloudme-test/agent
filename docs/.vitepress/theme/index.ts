// The default theme with the site's look: the site's colours and fonts (brand.gen.css, generated
// from its design tokens), Japanese spacing and the type scale (custom.css), the site's footer under every page (the layout-bottom
// slot), the site's three-way switch of the theme (theme-choice.ts), a chosen language kept as the site keeps it (language-choice.ts), a heading that keeps its place (hold-heading.ts), and VitePress's hard-coded English accessible names in the page's language.
// Stylesheets, components and code bundled into the theme: no inline script here (the start script for the theme is config.mts transformHead's).
import { defineComponent, h, onBeforeUnmount, onMounted, watch } from 'vue'
import { useData, useRoute, withBase, type Theme } from 'vitepress'
import DefaultTheme from 'vitepress/theme'
import type { DocsThemeConfig } from '../config.mts'
import SiteFooter from './SiteFooter.vue'
import { holdHeading } from './hold-heading.ts'
import { keepLanguage } from './language-choice.ts'
import { followTheme } from './theme-choice.ts'
import './brand.gen.css'
import './custom.css'

/**
 * VitePress writes five accessible names in English and has no setting for them: the header menu's hidden name ("Main Navigation",
 * VPNavBarMenu), the "…" button's ("extra navigation", VPNavBarExtra), the phone menu button's ("mobile navigation", VPNavBarHamburger),
 * the sidebar's ("Sidebar Navigation", VPSidebar) and the pager's ("Pager", VPDocFooter). They take the page's language
 * (themeConfig.navNames, config.mts) once the layout is mounted and after every route change, a language switch included.
 * Its components are neither replaced nor copied; Vue does not write these again, they are static in
 * its templates. The 404 page is rendered once, in English, and only hydrated in the page's language: Vue patches its texts then, not its
 * attributes, so its link's name and address are set here too.
 */
function useNavNames(): void {
  const { theme, site, localeIndex } = useData<DocsThemeConfig>()
  const route = useRoute()
  const apply = () => {
    const n = theme.value.navNames
    if (!n) return
    for (const [id, name] of [['main-nav-aria-label', n.main], ['sidebar-aria-label', n.sidebar], ['doc-footer-aria-label', n.pager]] as const) {
      const e = document.getElementById(id)
      if (e && e.textContent !== name) e.textContent = name
    }
    document.querySelector('.VPNavBarExtra > .button')?.setAttribute('aria-label', n.extra)
    document.querySelector('.VPNavBarHamburger')?.setAttribute('aria-label', n.mobile)
    const back = document.querySelector('.NotFound .link')
    const label = theme.value.notFound?.linkLabel
    if (back && label) {
      back.setAttribute('aria-label', label)
      back.setAttribute('href', withBase(site.value.locales[localeIndex.value]?.link ?? '/'))
    }
  }
  onMounted(apply)
  watch(() => route.path, apply, { flush: 'post' })
}

/** VitePress's layout with the site's footer in its layout-bottom slot, the site's theme and the names above. */
const Layout = defineComponent({
  name: 'CmtLayout',
  setup() {
    useNavNames()
    let stop: (() => void)[] = []
    onMounted(() => { stop = [followTheme(), keepLanguage(), holdHeading()] })
    onBeforeUnmount(() => stop.forEach((f) => f()))
    return () => h(DefaultTheme.Layout, null, { 'layout-bottom': () => h(SiteFooter) })
  },
})

export default { extends: DefaultTheme, Layout } satisfies Theme

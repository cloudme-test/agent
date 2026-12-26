// The theme of the docs is the site's: one choice for both (match the system, light, dark), kept under the site's key and published to the site's
// other pages the way the site's own switch does. The start script in every page's head (theme-boot.gen.mts, generated from the site's) has read it
// before the page is drawn; here it is changed. VitePress's own switch, with its own key and no "match the system", is not used (config.mts).
import { ref } from 'vue'

export const CHOICES = ['auto', 'b-light', 'b-dark'] as const
export type Choice = (typeof CHOICES)[number]
/** The choice in force. "auto" while the page is built; followTheme reads the reader's. */
export const choice = ref<Choice>('auto')

const DARK = '(prefers-color-scheme: dark)'
const isChoice = (v: string | null): v is Choice => (CHOICES as readonly (string | null)[]).includes(v)

/** What the start script does for a page: the choice and the theme on <html>, and VitePress's class for the dark one. */
function show(): void {
  const root = document.documentElement
  const dark = choice.value === 'auto' ? matchMedia(DARK).matches : choice.value === 'b-dark'
  root.setAttribute('data-theme-pref', choice.value)
  root.setAttribute('data-theme', dark ? 'b-dark' : 'b-light')
  root.classList.toggle('dark', dark)
  paintBar()
}

/** The browser's own bar has the colour of the page's ground, whichever theme it is in. */
function paintBar(): void {
  const ground = getComputedStyle(document.documentElement).getPropertyValue('--vp-c-bg').trim()
  if (ground) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', ground)
}

export function choose(c: Choice): void {
  choice.value = c
  show()
  try {
    localStorage.setItem('cmt.theme', c)
    localStorage.setItem('cmt.themeSrc', 'local')
  } catch { /* storage blocked: the choice lasts while this page is open */ }
  // The start script's: the cookie that the site's pages and its sister site read.
  ;(self as { cmtPrefs?: { write(kind: 'theme', value: Choice): void } }).cmtPrefs?.write('theme', c)
}

/** Once the page runs (the layout's mount): the choice the page was drawn in, and the system's changes while it is "auto". Returns what stops it. */
export function followTheme(): () => void {
  const drawn = document.documentElement.getAttribute('data-theme-pref')
  if (isChoice(drawn)) choice.value = drawn
  paintBar()
  const system = matchMedia(DARK)
  // Paper is light, whatever the screen is (custom.css has what else a printed page leaves out); after it the choice again.
  const paper = () => document.documentElement.classList.remove('dark')
  system.addEventListener('change', show)
  addEventListener('beforeprint', paper)
  addEventListener('afterprint', show)
  return () => {
    system.removeEventListener('change', show)
    removeEventListener('beforeprint', paper)
    removeEventListener('afterprint', show)
  }
}

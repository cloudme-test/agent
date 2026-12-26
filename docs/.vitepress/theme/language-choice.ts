// The language of the docs is the site's: a language chosen in one of VitePress's menus (the header's, its "…" menu, the phone's) is kept as the
// site's own switch keeps it, in the two cookies the server reads for a page opened at its address: the site's (language-cookie.ts) and the one
// shared with its sister site, which the start script's cmtPrefs writes. Without them the server goes by the browser's languages again and leads a
// reader who has chosen English back to Chinese with the next link from outside.
import { withBase } from 'vitepress'
import { languageCookie, languageOf } from './language-cookie.ts'

const MENUS = '.VPNavBarTranslations, .VPNavBarExtra .translations, .VPNavScreenTranslations'

function keep(tag: string): void {
  try {
    document.cookie = languageCookie(tag, location.protocol === 'https:')
  } catch { /* cookies blocked: the link still leads to the page in that language */ }
  ;(self as { cmtPrefs?: { write(kind: 'lang', value: string): void } }).cmtPrefs?.write('lang', tag)
}

/** Once the page runs (the layout's mount): keeps each language chosen in a menu, also one opened in a new tab. Returns what stops it. */
export function keepLanguage(): () => void {
  const onChoice = (e: MouseEvent): void => {
    const a = e.button < 2 && e.target instanceof Element && e.target.closest(MENUS) ? e.target.closest('a') : null
    if (a) keep(languageOf(new URL(a.href, location.href).pathname, withBase('/')))
  }
  // On the way down: the menu closes, and its links are gone, before the click comes back up.
  document.addEventListener('click', onChoice, true)
  document.addEventListener('auxclick', onChoice, true)
  return () => {
    document.removeEventListener('click', onChoice, true)
    document.removeEventListener('auxclick', onChoice, true)
  }
}

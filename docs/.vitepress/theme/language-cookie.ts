// The cookie a chosen language is kept in, and the language of an address: without Vue and VitePress, so that a test can hold both to the site's.
import { DEFAULT_TAG, DOCS_LOCALES, LOCALE_COOKIE } from '../locales.gen.mts'

/** The cookie as the site's own switch writes it: one year, the whole site; Secure on https. */
export const languageCookie = (tag: string, secure: boolean): string => `${LOCALE_COOKIE}=${encodeURIComponent(tag)}; Path=/; Max-Age=31536000; SameSite=Lax${secure ? '; Secure' : ''}`

/** The language a page of the docs is in, by its address; `base` is where the docs are ("/docs/"). */
export function languageOf(pathname: string, base: string): string {
  const first = pathname.startsWith(base) ? pathname.slice(base.length).split('/')[0] : ''
  return DOCS_LOCALES.find((l) => l.path !== '' && l.path === first)?.tag ?? DEFAULT_TAG
}

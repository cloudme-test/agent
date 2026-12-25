// A page opened at a heading stands at it, also when its letters arrive late. The fonts come after the page is laid out (the Cyrillic ones are asked for only
// then), and the text above the heading then takes other lines. VitePress works the place out and scrolls to it a frame later: letters that come after that,
// or in between, left the heading two to seven lines further down.
import { getScrollOffset } from 'vitepress'

const INPUT = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const
const frame = (): Promise<unknown> => new Promise((r) => requestAnimationFrame(r))

/** Call it once the page runs. When the letters are there it puts the heading where VitePress puts it; not once the reader has moved on. Returns what stops it. */
export function holdHeading(): () => void {
  let heading: HTMLElement | null = null
  try {
    heading = document.getElementById(decodeURIComponent(location.hash.slice(1)))
  } catch { /* an address that is no text: no heading */ }
  if (!heading) return () => {}
  const at = heading
  let held = true
  const stop = (): void => {
    held = false
    for (const type of INPUT) removeEventListener(type, stop, true)
  }
  for (const type of INPUT) addEventListener(type, stop, { capture: true, passive: true })
  // After VitePress's own scroll, which is in the first frame after its page is there.
  void frame().then(frame).then(() => document.fonts.ready).then(() => {
    if (held && at.isConnected) {
      const off = at.getBoundingClientRect().top - (getScrollOffset() - parseInt(getComputedStyle(at).paddingTop, 10))
      if (Math.abs(off) > 1) scrollBy({ top: off, behavior: 'instant' })
    }
    stop()
  })
  return stop
}

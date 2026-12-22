// `?raw` rather than `node:fs`: this suite has no Node type definitions
// (tsconfig's `types` is empty and @types/node is not a dependency), and the
// `*?raw` module declaration ships with `vite/client`, which src/types.d.ts
// already references. It also means the path is resolved by Vite exactly as the
// build sees it, instead of depending on `process.cwd()`.
import securityHeaders from '../../nginx-security-headers.conf?raw'
import { describe, expect, it } from 'vitest'

/**
 * The Content-Security-Policy is the only piece of this app whose mistakes are
 * invisible to every other test: it lives in an nginx config, no component
 * imports it, and a directive that is too tight does not throw — the browser
 * blocks the request and the page simply does not work.
 *
 * Measured 2026-10-27 in Chromium against the shipped policy, with hls.js 1.7.3
 * and a real master playlist:
 *
 *   media-src 'self'   → "Loading media from 'blob:…' violates … media-src
 *                        'self'". hls.js raises a fatal `levelLoadError` and the
 *                        player never shows a frame. Safari is unaffected
 *                        because it plays HLS natively and is never handed a
 *                        blob URL, which is exactly why this broke silently:
 *                        the one browser that gets tested by hand is the one
 *                        that does not need the allowance.
 *   worker-src 'self'  → the transmuxer worker is refused; hls.js falls back to
 *                        the main thread and playback still works, slower.
 *
 * So `blob:` in `media-src` is a hard requirement, and in `worker-src` it is a
 * requirement for the intended performance. Both are the page's own bytes —
 * hls.js only fetches same-origin URLs, which `connect-src 'self'` covers — so
 * neither widens what a compromised page could reach.
 */

/** The directive list out of the one `add_header Content-Security-Policy` line. */
function directive(directives: string, name: string): string[] {
  const entry = directives
    .split(';')
    .map((part) => part.trim())
    .find((part) => part === name || part.startsWith(`${name} `))
  if (!entry) return []
  return entry.split(/\s+/).slice(1)
}

function shippedCSP(): { directives: string; commentBlock: string } {
  const file = securityHeaders
  const match = /add_header\s+Content-Security-Policy\s+"([^"]+)"/.exec(file)
  if (!match) throw new Error('no Content-Security-Policy add_header in nginx-security-headers.conf')
  // The contiguous run of `#` lines immediately above the directive, which is
  // the block that explains it. A slice from the top of the file would also
  // match commentary about the earlier `add_header`s (nosniff, X-Frame-Options)
  // and make this test pass for the wrong reason.
  const lines = file.slice(0, match.index).split('\n')
  let first = lines.length
  for (let i = lines.length - 1; i >= 0; i -= 1) {
    const line = lines[i].trim()
    if (line === '') continue
    if (!line.startsWith('#')) break
    first = i
  }
  return {
    directives: match[1],
    commentBlock: lines.slice(first).join('\n'),
  }
}

describe('the shipped Content-Security-Policy', () => {
  it('TestCSPAllowsThePlayerToAttachItsOwnBlobMediaSource', () => {
    // The exact failure: hls.js assigns `video.src = URL.createObjectURL(ms)`.
    // Everything but Safari goes through this path.
    const { directives } = shippedCSP()
    expect(directive(directives, 'media-src')).toContain('blob:')
  })

  it('TestCSPAllowsTheHlsTransmuxerWorkerToStartFromABlob', () => {
    // `worker-src` does not inherit `script-src` for blob: URLs, so a worker
    // started from an object URL needs its own allowance. Without it playback
    // still works on the main thread, so the failure is invisible in a smoke
    // test and only shows up as a stutter.
    const { directives } = shippedCSP()
    expect(directive(directives, 'worker-src')).toContain('blob:')
  })

  it('TestCSPKeepsMediaAndConnectionsOnThisOrigin', () => {
    // The allowances above are for blobs, not for hosts: a `media-src` entry
    // naming a CDN would undo the whole point of the proxy, because the browser
    // would then be willing to fetch provider bytes directly if a URL ever
    // reached it.
    const { directives } = shippedCSP()
    const media = directive(directives, 'media-src')
    expect(media).toContain("'self'")
    expect(media.filter((source) => !source.startsWith("'") && source !== 'blob:')).toEqual([])
    // hls.js fetches playlists and segments with XHR, so `connect-src` is the
    // directive that actually constrains where it may go. The variable is empty or
    // the origin of a central Kratos (docker-entrypoint.d/20-kratos.sh).
    expect(directive(directives, 'connect-src')).toEqual(["'self'$kratos_connect_src"])
  })

  it('TestPermissionsPolicyAllowsPasskeys', () => {
    // `()` switches the API off for this page too: the browser then refuses every
    // passkey with a NotAllowedError that looks like the user cancelled.
    expect(securityHeaders).toContain('publickey-credentials-get=(self)')
    expect(securityHeaders).toContain('publickey-credentials-create=(self)')
  })

  it('TestCSPStillForbidsInlineScriptAndEval', () => {
    // A `blob:` allowance is only safe while the script that minted it came
    // from this bundle. `'unsafe-inline'` or `'unsafe-eval'` next to it would
    // make the blob just one of several ways in.
    const { directives } = shippedCSP()
    const script = directive(directives, 'script-src')
    expect(script).toEqual(["'self'"])
    expect(directive(directives, 'object-src')).toEqual(["'none'"])
  })
})

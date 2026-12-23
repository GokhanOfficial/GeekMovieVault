const ASS_OVERRIDE_RE = /\{\\[^}]*\}/g
const SUB_HTML_TAG_RE = /<\/?(?:font|b|i|u|s|c|span|div|br)(?:\s[^>]*)?>/gi
const VTT_TIMING_RE = /^\d{1,2}:\d{2}(?::\d{2})?\.\d{3}\s*-->\s*\d{1,2}:\d{2}(?::\d{2})?\.\d{3}/

/** Cue markup (`<i>`, `<c.x>`, `{\\an8}`) as plain text; ArtPlayer escapes what it draws. */
export function sanitizeCueText(text: string): string {
  return text.replace(ASS_OVERRIDE_RE, '').replace(/<[^>]+>/g, '')
}

/** Strips raw ASS/SSA override blocks ({\c&H...}, {\k42}, {\an8}) and inline HTML font tags from WebVTT cues. */
export function sanitizeVttText(vtt: string): string {
  return vtt
    .split('\n')
    .map((line) => {
      const trimmed = line.trim()
      if (!trimmed || trimmed.startsWith('WEBVTT') || VTT_TIMING_RE.test(trimmed)) {
        return line
      }
      return line
        .replace(ASS_OVERRIDE_RE, '')
        .replace(/\\N|\\n/g, '\n')
        .replace(/\\h/g, ' ')
        .replace(SUB_HTML_TAG_RE, '')
    })
    .join('\n')
}

export function formatClock(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds))
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
}

/** True when the browser can play HLS without help (Safari and iOS browsers). */
export function hasNativeHLS(video?: HTMLVideoElement | null): boolean {
  const el = video ?? (typeof document !== 'undefined' ? document.createElement('video') : null)
  if (!el || typeof el.canPlayType !== 'function') return false
  return el.canPlayType('application/vnd.apple.mpegurl') !== ''
}

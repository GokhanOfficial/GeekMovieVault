/**
 * Asks TMDB's CDN for a different rendition of an image it already named.
 * Any other host is returned untouched: there is no size segment to swap.
 */
export function tmdbSize(url: string | undefined | null, size: string): string {
  if (!url) return ''
  return url.replace(/^(https?:)?\/\/image\.tmdb\.org\/t\/p\/[^/]+\//, `https://image.tmdb.org/t/p/${size}/`)
}

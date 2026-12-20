import type { StreamSource } from '../api/media'
import { parseSourceQuality } from './sourceQuality'

/**
 * The copy a source list renders.
 *
 * These live in `lib/` rather than in the hook that used to own them because two
 * callers share them now: the progressive panel (which streams rows) and anything
 * that receives a whole `/sources` answer at once. They are pure string functions
 * with no state, so keeping them beside a hook made them look like part of its
 * lifecycle.
 */

/** The minimum a caller must know to explain an empty answer. */
export interface EmptySourceSummary {
  partial: boolean
  missing_providers: string[]
}

/**
 * What to show above an empty source list.
 *
 * `partial: true` with nothing in it is a SUCCESSFUL answer meaning "nobody
 * answered inside the budget" — the difference between "this title is not on any
 * provider we know" and "the providers were slow", and the second one is worth a
 * retry prompt rather than an outage message. The named providers make it concrete
 * instead of vague.
 */
export function emptySourcesMessage(data: EmptySourceSummary | null): string {
  if (!data) return 'Bu başlık için kaynak bulunamadı.'
  if (!data.partial) return 'Bu başlık için kaynak bulunamadı.'
  const missing = data.missing_providers ?? []
  if (missing.length === 0) {
    return 'Sağlayıcılar zamanında yanıt vermedi. Tekrar dene.'
  }
  return `Sağlayıcılar zamanında yanıt vermedi (${missing.join(', ')}). Tekrar dene.`
}

/**
 * The quiet line shown when SOME sources arrived and others did not.
 *
 * Not a warning: the list above it is usable, and nothing here says anything is
 * broken. A viewer who wanted 1080p and sees only 720p has no way to know that the
 * provider who usually has it simply missed the budget, and so cannot know that
 * retrying would help.
 */
export function partialSourcesMessage(data: EmptySourceSummary): string {
  const missing = data.missing_providers ?? []
  return missing.length > 0
    ? `Bazı sağlayıcılar zamanında yanıt vermedi (${missing.join(', ')}). Tekrar deneyerek daha fazla kaynak bulabilirsin.`
    : 'Bazı sağlayıcılar zamanında yanıt vermedi. Tekrar deneyerek daha fazla kaynak bulabilirsin.'
}

/**
 * "provider-a · 1080p · tr" — the label a source row shows.
 *
 * The display name wins when a provider supplied one: `provider` is the
 * namespaced working key (`<manifest_id>-<provider_id>`), which is not a string to
 * put in front of a viewer.
 */
export function sourceLabel(source: StreamSource): string {
  const quality = parseSourceQuality(source.quality)
  return [source.display || source.provider, quality.tier || source.quality, ...quality.extras, source.lang]
    .filter(Boolean)
    .join(' · ')
}

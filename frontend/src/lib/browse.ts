import { MEDIA_TYPE_LABEL, toMediaTypeFilter, type BrowseOut } from '../api/media'
import { t } from '../i18n/core'

/**
 * What a browse response actually promises, as opposed to what was asked for.
 *
 * The old version of this file carried three diagnoses — a bounded sort window,
 * its truncation, and the Korean union's partial/empty state — because the
 * retired upstream had no sort parameter and no Korean category, so the server
 * had to fake both and had to tell the page how badly. TMDB has `sort_by`, a
 * page number and `with_original_language`, and the backend answers with the
 * catalogue's own ordering. The diagnoses are gone rather than kept as
 * always-false flags: a flag that can never be true is a lie the next reader
 * will build on.
 *
 * What is left is one real question, and one honest answer about counts.
 */

export interface BrowseReading {
  /** `total` is a real catalogue count and may be stated as one. */
  totalExact: boolean
  /** Items loaded so far in this grid, i.e. what the user can count. */
  loaded: number
  /**
   * Number of items the current page set claims, or null when the server did
   * not give an exact total. Never derived from a non-exact `total`.
   */
  total: number | null
  /**
   * True when the response asks for one kind of catalogue and reports another.
   *
   * This is the one failure the old markers leave behind in a form that still
   * matters. `applied_filters.type` is always echoed, including as the empty
   * string for "all types", so a mismatch means the server substituted a
   * different catalogue than the tab names — which is worth saying out loud
   * rather than rendering a grid under a heading it does not match.
   */
  typeMismatch: string
}

/**
 * Summarises one browse response into what the page is allowed to claim.
 *
 * `loadedOverride` exists for the paged case. `data.items` is *this request's*
 * page, so for the page-2 response it is 12 rows, not the 36 the user is
 * looking at — and `loaded` is documented as "items loaded so far in this
 * grid, i.e. what the user can count". A caller that has the real number
 * already passes it; one that does not (and one that has not been paged at all)
 * reads the page length, which is the right answer for a single-page grid.
 */
export function readBrowse(
  data: BrowseOut,
  loadedOverride?: number,
  requestedType = '',
): BrowseReading {
  const loaded = loadedOverride ?? (data.items ?? []).length
  const appliedType = data.applied_filters?.type
  const substituted =
    typeof appliedType === 'string' && appliedType !== requestedType
      ? typeSubstitutedNotice(requestedType, appliedType)
      : ''
  return {
    totalExact: data.total_exact === true,
    loaded,
    total: data.total_exact === true ? data.total : null,
    typeMismatch: substituted,
  }
}

/**
 * Folds a freshly appended page into the reading the header is already showing.
 *
 * A page-2 response is not a second independent reading of the result set, it
 * is a continuation of the first one, and taking it wholesale is how the header
 * ended up claiming "12 sonuç yüklendi" over 36 cards. `loaded` and `totalExact`
 * describe the whole grid, so they come from the accumulated state; the
 * mismatch notice describes the request the user just made, so it comes from the
 * new page.
 */
export function mergePagedBrowse(first: BrowseReading, next: BrowseReading): BrowseReading {
  return {
    ...next,
    loaded: next.loaded,
    totalExact: first.totalExact && next.totalExact,
    total: next.totalExact ? next.total : null,
    typeMismatch: next.typeMismatch || first.typeMismatch,
  }
}

function typeName(type: string): string {
  if (!type) return t('browse.allTypes')
  const known = toMediaTypeFilter(type)
  return known ? MEDIA_TYPE_LABEL[known] : type
}

function typeSubstitutedNotice(requested: string, applied: string): string {
  return t('browse.typeSubstituted', { requested: typeName(requested), applied: typeName(applied) })
}

/** The catalogue stops counting here; a larger total means "at least this many". */
const COUNT_CEILING = 20_000

/**
 * `total` for the header, qualified when it is not a catalogue count.
 *
 * "128 sonuç" is a claim about the catalogue; a page-local set makes it a claim
 * about that set, and the difference is the whole reason `total_exact` exists.
 * The qualifier is part of the string so it cannot be dropped by a caller that
 * only wanted the number.
 */
export function resultCountLabel(reading: BrowseReading): string {
  if (reading.total != null) {
    return reading.total > COUNT_CEILING
      ? t('browse.resultsOver', { count: COUNT_CEILING })
      : t('browse.results', { count: reading.total })
  }
  return t('browse.resultsLoaded', { count: reading.loaded })
}

/**
 * The marker for a filter the server did not apply as asked.
 *
 * `applied_filters` echoes what the server did, so comparing it with what the
 * page asked for is what notices a rejected filter. An empty string means the
 * two agree.
 *
 * The limit half catches a CLAMP, not TMDB's page size. The server accepts
 * `limit` up to 60 and echoes the value it settled on, so asking for 500 comes
 * back with `applied_filters.limit: 60` and this notice explains why the grid is
 * shorter than the page asked for. What it cannot see is TMDB's own fixed 20
 * rows per page: a request for 24 is echoed back as 24 and answered with 20,
 * because the server truncates rows with `limitItems` after the catalogue call.
 * `returned` is the honest number there, and the grid counts rows rather than
 * trusting either field — see `reading.loaded`.
 */
export function appliedFilterNotice(data: BrowseOut, requested: { limit: number; type: string }): string {
  const appliedLimit = data.applied_filters?.limit
  if (typeof appliedLimit === 'number' && appliedLimit !== requested.limit) {
    return t('browse.limitChanged', { requested: requested.limit, applied: appliedLimit })
  }
  const appliedType = data.applied_filters?.type
  if (typeof appliedType === 'string' && appliedType !== requested.type) {
    return typeSubstitutedNotice(requested.type, appliedType)
  }
  return ''
}

import type { FavoriteOut, FavoritesOut } from '../api/favorites'

/**
 * Applies a successful `DELETE /favorites/{id}/{type}` to the list already on
 * screen.
 *
 * Every field the server derives from the rows it *returned* has to move with
 * them. The page used to filter `items` and decrement `total` on its own, which
 * left the rest of the payload describing a list that no longer existed:
 *
 * - `unresolved` and `degraded` are rendered in the page header, so deleting the
 *   only unresolved favourite left the page announcing "1 kaydı çözümlenemedi"
 *   above a grid with nothing unresolved in it.
 * - `counts` and `counted` are the numbers a genre/type filter labels itself
 *   with, so they kept counting the deleted row until the next reload.
 *
 * Recomputing from the surviving rows is the version that cannot drift:
 * `internal/handler/favorites.go` derives all of them in one loop over `items`,
 * so this mirrors the server instead of re-deriving the arithmetic by hand.
 */
export function removeFavoriteFromList(state: FavoritesOut, target: FavoriteOut): FavoritesOut {
  const items = state.items.filter((favorite) => favorite.id !== target.id)

  const counts: Record<string, number> = { ...state.counts }
  // Each genre of the removed row loses one. A key that reaches zero is deleted
  // rather than left at 0, because a filter renders "0" as a bucket the user can
  // click and that can then never return a row.
  for (const genre of target.genres) {
    const remaining = (counts[genre.key] ?? 0) - 1
    if (remaining > 0) counts[genre.key] = remaining
    else delete counts[genre.key]
  }

  const unresolved = items.filter((favorite) => !favorite.resolved).length

  return {
    ...state,
    items,
    counts,
    // The handler sets `total` and `counted` to the same value: both are the
    // number of rows that exist in this response and therefore contributed to
    // `counts`. Recomputing from `items.length` stays correct for a truncated
    // list, where decrementing the reported numbers would not.
    total: items.length,
    counted: items.length,
    unresolved,
    degraded: unresolved > 0,
  }
}

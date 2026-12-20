import { describe, expect, it } from 'vitest'
import { removeFavoriteFromList } from './favorites'
import { makeFavorite, makeFavorites, makeMediaItem } from '../test/factories'

/**
 * `counts`/`counted` are not rendered anywhere, which is exactly why they went
 * stale: nothing on screen changed when the page filtered `items` and left the
 * counters alone, so no integration test could see the drift. These are the
 * assertions that do see it, and they also pin the rule the backend applies
 * (`internal/handler/favorites.go` derives all of them in one loop over `items`).
 */
describe('removeFavoriteFromList', () => {
  it('TestRemoveFavoriteFromListDropsTheRowAndShrinksTheTotal', () => {
    const first = makeFavorite({ id: 1, item: makeMediaItem({ id: 'tmdb:movie:100', title: 'Bir' }) })
    const second = makeFavorite({ id: 2, item: makeMediaItem({ id: 'tmdb:movie:200', title: 'İki' }) })
    const state = makeFavorites({ items: [first, second], total: 2 })

    const next = removeFavoriteFromList(state, first)

    expect(next.items).toEqual([second])
    expect(next.total).toBe(1)
    expect(next.counted).toBe(1)
  })

  it('TestRemoveFavoriteFromListDecrementsTheGenreOfTheRemovedRow', () => {
    const action = makeMediaItem({ id: 'tmdb:movie:1', genres: [{ key: 'aksiyon', label_tr: 'Aksiyon' }] })
    const drama = makeMediaItem({ id: 'tmdb:movie:2', genres: [{ key: 'dram', label_tr: 'Dram' }] })
    const gone = makeFavorite({ id: 1, item: action, genres: [{ key: 'aksiyon', label_tr: 'Aksiyon' }] })
    const kept = makeFavorite({ id: 2, item: drama, genres: [{ key: 'dram', label_tr: 'Dram' }] })
    const state = makeFavorites({ items: [gone, kept], counts: { aksiyon: 1, dram: 1 } })

    const next = removeFavoriteFromList(state, gone)

    // The genre only the deleted row carried is gone, the other one is untouched.
    expect(next.counts).toEqual({ dram: 1 })
  })

  it('TestRemoveFavoriteFromListKeepsAGenreThatOtherRowsStillCarry', () => {
    const first = makeFavorite({ id: 1, genres: [{ key: 'dram', label_tr: 'Dram' }] })
    const second = makeFavorite({ id: 2, genres: [{ key: 'dram', label_tr: 'Dram' }] })
    const state = makeFavorites({ items: [first, second], counts: { dram: 2 } })

    expect(removeFavoriteFromList(state, first).counts).toEqual({ dram: 1 })
  })

  it('TestRemoveFavoriteFromListEmptiesTheLastRowOfAGenre', () => {
    // A key left at 0 renders as a bucket the user can click that can then never
    // return a row, so it has to disappear with the row that was its last one.
    const only = makeFavorite({ id: 1, genres: [{ key: 'dram', label_tr: 'Dram' }] })
    const state = makeFavorites({ items: [only], counts: { dram: 1 } })

    const next = removeFavoriteFromList(state, only)

    expect(next.counts).toEqual({})
    expect('dram' in next.counts).toBe(false)
  })

  it('TestRemoveFavoriteFromListRecountsTheUnresolvedRows', () => {
    const unresolved = makeFavorite({ id: 1, resolved: false })
    const resolved = makeFavorite({ id: 2 })
    const state = makeFavorites({ items: [unresolved, resolved], unresolved: 1, degraded: true })

    expect(removeFavoriteFromList(state, unresolved)).toMatchObject({ unresolved: 0, degraded: false })
    // And the other direction: the counter goes back up when a resolved row is
    // the one removed, so the rule is a recount rather than a decrement.
    expect(removeFavoriteFromList(state, resolved)).toMatchObject({ unresolved: 1, degraded: true })
  })

  it('TestRemoveFavoriteFromListLeavesTheStateItWasGivenAlone', () => {
    // `setData` hands the helper the previous state object; mutating it in place
    // would corrupt what React is still comparing against.
    const only = makeFavorite({ id: 1 })
    const state = makeFavorites({ items: [only], counts: { dram: 1 } })

    removeFavoriteFromList(state, only)

    expect(state.items).toEqual([only])
    expect(state.counts).toEqual({ dram: 1 })
  })
})

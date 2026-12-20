import { describe, expect, it } from 'vitest'
import { ADMIN_NAV, PRIMARY_NAV, SETTINGS_NAV, accountItemsFor, isActivePath } from './nav'

describe('navigation lists', () => {
  it('hides the admin panel from regular users and offers it to admins', () => {
    expect(accountItemsFor(false)).toEqual([SETTINGS_NAV])
    expect(accountItemsFor(true)).toEqual([SETTINGS_NAV, ADMIN_NAV])
  })
})

describe('isActivePath', () => {
  it('TestIsActivePathTreatsRootAsHome', () => {
    // "/" redirects to /home, so the home item must light up on both.
    expect(isActivePath('/', '/home')).toBe(true)
    expect(isActivePath('/home', '/home')).toBe(true)
  })

  it('TestIsActivePathMatchesNestedPaths', () => {
    expect(isActivePath('/library/12', '/library')).toBe(true)
    // Favourites live inside the library.
    expect(isActivePath('/favorites', '/library')).toBe(true)
    expect(isActivePath('/admin/users', '/admin')).toBe(true)
  })

  it('TestIsActivePathDoesNotMatchPrefixes', () => {
    // "/favoritesx" must not highlight "Favoriler".
    expect(isActivePath('/favoritesx', '/favorites')).toBe(false)
    expect(isActivePath('/searching', '/search')).toBe(false)
    expect(isActivePath('/home/extra', '/home')).toBe(false)
  })

  it('TestIsActivePathOnlyMatchesOneItemAtATime', () => {
    const path = '/search'
    const active = PRIMARY_NAV.filter((item) => isActivePath(path, item.path))
    expect(active).toHaveLength(1)
  })
})

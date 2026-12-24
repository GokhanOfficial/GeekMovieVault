import type { ComponentType } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { Outlet, Route, Routes } from 'react-router-dom'
import { lazyRoute } from './lazyRoute'
import { renderRoute } from '../test/render'
import { t } from '../i18n'

const LOADING = t('common.loadingEllipsis')

/** A page whose code arrives when the test says so. */
function slowPage(text: string) {
  let deliver: () => void = () => undefined
  const load = vi.fn(
    () =>
      new Promise<{ default: ComponentType }>((resolve) => {
        deliver = () => resolve({ default: () => <p>{text}</p> })
      }),
  )
  return { Page: lazyRoute(load), load, deliver: () => act(async () => deliver()) }
}

function renderPages(Next: ComponentType) {
  const Home = lazyRoute(async () => ({ default: () => <p>home page</p> }))
  return renderRoute(
    <Routes>
      <Route element={<Outlet />}>
        <Route path="/home" element={<Home />} />
        <Route path="/next" element={<Next />} />
      </Route>
    </Routes>,
    '/home',
  )
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('lazyRoute', () => {
  it('TestLazyRouteReplacesTheOldPageAtOnceWhileTheNextOneLoads', async () => {
    const next = slowPage('next page')
    const { navigate } = renderPages(next.Page)
    await screen.findByText('home page')

    navigate('/next')
    expect(screen.queryByText('home page')).toBeNull()
    expect(screen.getByRole('status')).toHaveTextContent(LOADING)

    await next.deliver()
    expect(await screen.findByText('next page')).toBeInTheDocument()
  })

  it('TestLazyRouteShowsAPreloadedPageWithoutALoadingState', async () => {
    const next = slowPage('next page')
    const { navigate } = renderPages(next.Page)
    await screen.findByText('home page')
    const preloaded = next.Page.preload()
    await next.deliver()
    await preloaded

    navigate('/next')
    expect(screen.getByText('next page')).toBeInTheDocument()
    expect(next.load).toHaveBeenCalledTimes(1)
  })

  it('TestLazyRouteAsksAgainAfterAFailedPreload', async () => {
    const load = vi
      .fn<() => Promise<{ default: ComponentType }>>()
      .mockRejectedValueOnce(new TypeError('Failed to fetch dynamically imported module'))
      .mockResolvedValue({ default: () => <p>next page</p> })
    const Page = lazyRoute(load)

    await expect(Page.preload()).resolves.toBeUndefined()
    render(<Page />)
    expect(await screen.findByText('next page')).toBeInTheDocument()
  })
})

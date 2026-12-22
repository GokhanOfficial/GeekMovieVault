import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import type { InternalAxiosRequestConfig } from 'axios'
import { useEffect } from 'react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import api from './client'
import { AuthProvider } from '../auth/AuthContext'
import AppLayout from '../components/layout/AppLayout'
import { resetI18n, setLanguage } from '../i18n/core'

const requests: InternalAxiosRequestConfig[] = []
const headerOf = (url: string) => requests.filter((r) => r.url === url).map((r) => r.headers.get('X-UI-Language'))
const realAdapter = api.defaults.adapter

beforeEach(() => {
  requests.length = 0
  api.defaults.adapter = async (config) => {
    requests.push(config)
    const data =
      config.url === '/auth/session'
        ? { user: { id: 1, username: 'demo-user', display_name: 'Demo User', ui_language: 'en' } }
        : {}
    return { data, status: 200, statusText: 'OK', headers: {}, config }
  }
})

afterEach(() => {
  // Unmount first: the reset changes the language, and a mounted page would fetch again.
  cleanup()
  api.defaults.adapter = realAdapter
  resetI18n()
})

it('follows a language change, and stays off other origins', async () => {
  await api.get('/media/home')
  await setLanguage('de')
  await api.get('/media/home')
  await api.get('https://other.example/x')
  expect(headerOf('/media/home')).toEqual(['tr', 'de'])
  expect(headerOf('https://other.example/x')).toEqual([undefined])
})

it('sends the account language on the first catalogue request, and refetches after a change', async () => {
  const mounted = vi.fn()
  function Catalogue() {
    useEffect(() => {
      mounted()
      void api.get('/media/home')
    }, [])
    return <p>catalogue</p>
  }
  render(
    <MemoryRouter initialEntries={['/home']}>
      <AuthProvider>
        <Routes>
          <Route element={<AppLayout />}>
            <Route path="/home" element={<Catalogue />} />
          </Route>
        </Routes>
      </AuthProvider>
    </MemoryRouter>,
  )
  await screen.findByText('catalogue')
  expect(headerOf('/media/home')).toEqual(['en'])

  await act(async () => {
    await setLanguage('fr')
  })
  await waitFor(() => expect(headerOf('/media/home')).toEqual(['en', 'fr']))
  expect(mounted).toHaveBeenCalledTimes(2)
})

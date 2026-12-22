import { afterEach, describe, it } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import type { Manifest } from '../../api/admin'
import { plural, registerLocale, resetI18n, setLanguage } from '../../i18n'
import { ManifestProviders } from './ManifestProviders'

const english = async () => ({
  default: {
    admin: {
      category: { movie: 'movie' },
      providers: {
        title: 'Providers',
        uses: plural({ one: '{count} use', other: '{count} uses' }),
      },
    },
  },
})

const manifest = {
  id: '1',
  providers: [{ id: 'provider-a', name: 'Provider A', categories: ['movie'], sha256: '', play_count: 2 }],
} as unknown as Manifest

afterEach(() => resetI18n())

describe('admin language', () => {
  it('re-renders in another language', async () => {
    registerLocale('en', english)
    render(<ManifestProviders manifest={manifest} isBusy={() => false} onToggle={() => {}} />)
    screen.getByText('2 kullanım')

    await act(async () => {
      await setLanguage('en')
    })

    screen.getByRole('heading', { name: 'Providers' })
    screen.getByText('2 uses')
    screen.getByText('movie')
  })
})

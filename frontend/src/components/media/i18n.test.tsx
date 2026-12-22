import { afterEach, describe, expect, it } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { registerLocale, resetI18n, setLanguage } from '../../i18n'
import tr from '../../i18n/locales/tr'
import SourcesPanel from './SourcesPanel'
import MediaCard from './MediaCard'
import { ContinueWatchingCard } from './ContinueWatchingRow'
import TrackPanel from './player/TrackPanel'
import { groupSubtitles } from './player/tracks'
import AddonShelfRow from './AddonShelfRow'

/** Every message prefixed with "~", so anything left in Turkish stands out. */
function standIn(node: unknown): unknown {
  if (typeof node === 'string') return `~${node}`
  return Object.fromEntries(Object.entries(node as object).map(([key, value]) => [key, standIn(value)]))
}

async function switchLanguage() {
  registerLocale('en', async () => ({ default: standIn(tr) }))
  await act(async () => {
    await setLanguage('en')
  })
}

afterEach(() => act(() => resetI18n()))

describe('media components in another language', () => {
  it('words an addon shelf type and an unnamed heading, and keeps the addon label', async () => {
    const card = { token: 't1', title: 'Card', poster: '', year: '2020', type: 'movie' as const, source: '', rating: 0 }
    render(
      <MemoryRouter>
        <AddonShelfRow
          shelf={{ key: 'k', title: 'Filmler', subtitle: 'Film · addon-1', source: '', type: 'movie', items: [card] }}
        />
      </MemoryRouter>,
    )
    expect(screen.getByRole('heading', { name: /^Filmler/ })).toBeInTheDocument()
    expect(screen.getByText('Film, addon-1')).toBeInTheDocument()
    await switchLanguage()
    expect(screen.getByRole('heading', { name: /^~Filmler/ })).toBeInTheDocument()
    expect(screen.getByText('~Film, addon-1')).toBeInTheDocument()
  })

  it('lists subtitles in the interface language first', async () => {
    const track = (lang: string) => ({ id: lang, lang, srclang: lang, label: lang, source: 'x', url: `/${lang}` })
    const ids = () => groupSubtitles([], ['de', 'en', 'tr'].map(track)).map((group) => group.id)
    expect(ids()).toEqual(['tr', 'en', 'de'])
    await switchLanguage()
    expect(ids()[0]).toBe('en')
  })

  it('re-renders cards and translates the sidecar language tags while filtering on the raw value', async () => {
    render(
      <MemoryRouter>
        <SourcesPanel
          subtitle=""
          signedIn
          target={{ mediaId: 'tmdb:movie:1', type: 'movie' }}
          onSelect={() => {}}
          onRetry={() => {}}
          state={{
            status: 'done',
            sources: [
              { id: 'a', provider: 'provider-a', display: 'A', quality: '1080p', lang: 'TR Dublaj', format: 'hls' },
            ],
            providers: [],
            missing: [],
            partial: false,
            error: '',
          } as never}
        />
        <MediaCard item={{ id: 'tmdb:movie:1', type: 'movie', title: 'Sample', poster: '', vote_average: 7 } as never} />
        <ContinueWatchingCard
          item={{ media_id: 'm', media_type: 'movie', title: 'Sample', season: 0, episode: 0, duration_seconds: 3600, position_seconds: 0 } as never}
        />
      </MemoryRouter>,
    )
    expect(screen.getByText('TR Dublaj')).toBeInTheDocument()
    await switchLanguage()
    expect(screen.getByText('~TR Dublaj')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '~Kaynaklar' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '~Sample — Film detaylarını aç' })).toBeInTheDocument()
    expect(screen.getByText('~1 sa kaldı')).toBeInTheDocument()
    expect(screen.getByText('~Poster yok')).toBeInTheDocument()
  })

  it('re-renders the track panel, group names included', async () => {
    render(
      <TrackPanel
        audioTracks={[]}
        currentAudioTrack={0}
        onAudio={() => {}}
        embedded={[{ id: 0, name: 'x' }]}
        external={[]}
        selectedSubtitle=""
        onSubtitle={() => {}}
        canShift
        offset={0}
        onOffset={() => {}}
        look={{ size: 'medium', background: 'shadow' }}
        onLook={() => {}}
        onClose={() => {}}
      />,
    )
    await switchLanguage()
    expect(screen.getByRole('dialog', { name: '~Ses ve altyazı' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /~Diğer/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '~Filmin kendi altyazısı' })).toBeInTheDocument()
  })
})

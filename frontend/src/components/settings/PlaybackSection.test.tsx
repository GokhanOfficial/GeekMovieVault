import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Preferences } from '../../api/preferences'
import { languageDisplayName, resetI18n, setLanguage, t } from '../../i18n'
import { callsTo, deferredResponse, onRoute, replyWith, resetApiMock } from '../../test/apiMock'
import { axe } from '../../test/axe'
import { PlaybackSection } from './PlaybackSection'
import { resetPlaybackStore } from './playbackStore'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const URL = '/user/preferences'

function stored(overrides: Partial<Preferences> = {}): Preferences {
  return {
    ui_language: null,
    remember_tracks: true,
    playback: {
      movie: { audio: ['', ''], subtitle: ['', ''] },
      series: { audio: ['ja', 'en'], subtitle: ['de', ''] },
    },
    ...overrides,
  }
}

/** A server that applies each partial update to what it holds. */
function serve(initial = stored()) {
  let held = initial
  replyWith('get', URL, held)
  const apply = (body: unknown) => {
    const patch = body as Partial<Preferences>
    held = { ...held, ...patch, playback: { ...held.playback, ...patch.playback } }
    replyWith('get', URL, held)
    return { data: held }
  }
  onRoute('put', URL, (call) => apply(call.body))
  return apply
}

type Field = 'audioPrimary' | 'audioSecondary' | 'subtitlePrimary' | 'subtitleSecondary'

const select = (group: 'movie' | 'series', field: Field) =>
  screen.getByRole('combobox', {
    name: `${t(`settings.playback.groups.${group}`)} ${t(`settings.playback.${field}`)}`,
  })
const remember = () => screen.getByRole('switch', { name: t('settings.playback.remember') })
const sent = (method: 'get' | 'put' | 'delete', url: string) => callsTo(url).filter((call) => call.method === method)
const bodies = () => sent('put', URL).map((call) => call.body)

async function ready() {
  const view = render(<PlaybackSection />)
  await screen.findByRole('switch')
  return view
}

beforeEach(() => {
  resetApiMock()
  resetPlaybackStore()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  resetI18n()
  vi.restoreAllMocks()
})

describe('PlaybackSection', () => {
  it('shows a quiet loading state, then the stored choices, accessibly', async () => {
    serve()
    const { container } = render(<PlaybackSection />)
    expect(screen.getByTestId('playback-loading')).toHaveAttribute('aria-busy', 'true')
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument()

    expect(await screen.findAllByRole('combobox')).toHaveLength(8)
    expect(select('series', 'audioPrimary')).toHaveValue('ja')
    expect(select('series', 'audioSecondary')).toHaveValue('en')
    expect(select('movie', 'audioPrimary')).toHaveValue('')
    expect(remember()).toHaveAttribute('aria-checked', 'true')
    expect(await axe(container)).toHaveNoViolations()
    // axe walks every option of eight selects; slow on a loaded runner.
  }, 15_000)

  it('offers a retry instead of empty selects when loading fails', async () => {
    onRoute('get', URL, () => {
      throw new Error('offline')
    })
    render(<PlaybackSection />)
    expect(await screen.findByRole('alert')).toHaveTextContent(t('settings.playback.loadFailed'))
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument()

    serve()
    await userEvent.click(screen.getByRole('button', { name: t('settings.playback.retry') }))
    expect(await screen.findAllByRole('combobox')).toHaveLength(8)
  })

  it('saves a change, sending only that group, whole', async () => {
    serve()
    await ready()
    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'tr')
    expect(select('movie', 'audioPrimary')).toHaveValue('tr')
    await waitFor(() =>
      expect(bodies()).toEqual([{ playback: { movie: { audio: ['tr', ''], subtitle: ['', ''] } } }]),
    )
  })

  it('locks the secondary without a primary and leaves the primary out of it', async () => {
    serve()
    await ready()
    expect(select('movie', 'audioSecondary')).toBeDisabled()
    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'fr')
    const secondary = select('movie', 'audioSecondary')
    expect(secondary).toBeEnabled()
    expect(within(secondary).queryByRole('option', { name: languageDisplayName('fr') })).not.toBeInTheDocument()
  })

  it('moves the secondary up, and drops it when it becomes the primary', async () => {
    serve()
    await ready()
    await userEvent.selectOptions(select('series', 'audioPrimary'), '')
    expect(select('series', 'audioPrimary')).toHaveValue('en')
    expect(select('series', 'audioSecondary')).toHaveValue('')

    await userEvent.selectOptions(select('series', 'audioSecondary'), 'ko')
    await userEvent.selectOptions(select('series', 'audioPrimary'), 'ko')
    expect(select('series', 'audioSecondary')).toHaveValue('')
  })

  it('sends quick changes one at a time and ends on the last one', async () => {
    const apply = serve()
    const first = deferredResponse()
    let requests = 0
    onRoute('put', URL, (call) => {
      requests += 1
      return requests === 1 ? first.promise.then(() => apply(call.body)) : apply(call.body)
    })
    await ready()

    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'tr')
    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'de')
    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'es')
    await userEvent.click(remember())
    expect(bodies()).toHaveLength(1)

    await act(async () => first.resolve({ data: null }))
    await waitFor(() => expect(bodies()).toHaveLength(2))
    expect(bodies()[1]).toEqual({
      remember_tracks: false,
      playback: { movie: { audio: ['es', ''], subtitle: ['', ''] } },
    })
    expect(select('movie', 'audioPrimary')).toHaveValue('es')
    expect(remember()).toHaveAttribute('aria-checked', 'false')
  })

  it('returns to what the server holds when a save fails', async () => {
    serve()
    onRoute('put', URL, () => {
      throw new Error('offline')
    })
    await ready()
    await userEvent.selectOptions(select('series', 'audioPrimary'), 'it')
    expect(await screen.findByRole('alert')).toHaveTextContent(t('settings.playback.saveFailed'))
    expect(select('series', 'audioPrimary')).toHaveValue('ja')
  })

  it('keeps a newer change when the save before it fails', async () => {
    const apply = serve()
    const first = deferredResponse()
    let requests = 0
    onRoute('put', URL, (call) => {
      requests += 1
      return requests === 1 ? first.promise : apply(call.body)
    })
    await ready()
    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'tr')
    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'de')
    await act(async () => first.reject(new Error('offline')))

    await waitFor(() => expect(bodies()).toHaveLength(2))
    expect(select('movie', 'audioPrimary')).toHaveValue('de')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('finishes queued saves after the page is left, before reading again', async () => {
    const apply = serve()
    const first = deferredResponse()
    onRoute('put', URL, (call) => first.promise.then(() => apply(call.body)))
    const view = await ready()
    await userEvent.selectOptions(select('movie', 'audioPrimary'), 'tr')
    view.unmount()

    render(<PlaybackSection />)
    expect(sent('get', URL)).toHaveLength(1)
    await act(async () => first.resolve({ data: null }))
    await screen.findByRole('switch')
    expect(select('movie', 'audioPrimary')).toHaveValue('tr')
  })

  it('switches remembering off', async () => {
    serve()
    await ready()
    await userEvent.click(remember())
    expect(remember()).toHaveAttribute('aria-checked', 'false')
    await waitFor(() => expect(bodies()).toEqual([{ remember_tracks: false }]))
  })

  it('deletes remembered picks only after a confirmation', async () => {
    serve()
    replyWith('delete', '/user/track-choices', null)
    await ready()
    const open = () => userEvent.click(screen.getByRole('button', { name: t('settings.playback.clear') }))

    await open()
    await userEvent.click(screen.getByRole('button', { name: t('settings.playback.clearCancel') }))
    expect(sent('delete', '/user/track-choices')).toHaveLength(0)

    await open()
    expect(screen.getByRole('dialog')).toHaveTextContent(t('settings.playback.clearConfirm'))
    await userEvent.click(screen.getByRole('button', { name: t('settings.playback.clearAction') }))
    expect(sent('delete', '/user/track-choices')).toHaveLength(1)
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(t('settings.playback.cleared')))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('says so when the picks could not be deleted', async () => {
    serve()
    onRoute('delete', '/user/track-choices', () => {
      throw new Error('offline')
    })
    await ready()
    await userEvent.click(screen.getByRole('button', { name: t('settings.playback.clear') }))
    await userEvent.click(screen.getByRole('button', { name: t('settings.playback.clearAction') }))
    expect(await screen.findByRole('alert')).toHaveTextContent(t('settings.playback.clearFailed'))
    expect(screen.getByRole('status')).toBeEmptyDOMElement()
  })

  it('names and sorts languages in the interface language', async () => {
    serve()
    await ready()
    await act(() => setLanguage('de'))

    const names = within(select('movie', 'audioPrimary'))
      .getAllByRole('option')
      .slice(1)
      .map((option) => option.textContent ?? '')
    expect(names).toHaveLength(11)
    expect(names).toContain('Japanisch')
    expect(names).toEqual([...names].sort(new Intl.Collator('de').compare))
    expect(select('series', 'audioPrimary')).toHaveValue('ja')
  })
})

import { expect, it, vi } from 'vitest'
import { onRoute } from '../test/apiMock'
import { forgetUnsaved, saveInBackground, unsavedChoice } from './trackChoiceSaver'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

it('forgets a pick that could not be saved once the viewer deletes the saved picks', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  onRoute('put', '/user/track-choice/tmdb:serie:1', () => {
    throw new Error('offline')
  })
  saveInBackground(1, 'tmdb:serie:1', { audio: { lang: 'en', name: 'English' } })
  await vi.waitFor(() => expect(console.error).toHaveBeenCalled())
  expect(unsavedChoice(1, 'tmdb:serie:1')).toEqual({ audio: { lang: 'en', name: 'English' } })

  forgetUnsaved()
  expect(unsavedChoice(1, 'tmdb:serie:1')).toEqual({})
})

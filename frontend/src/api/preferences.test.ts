import { describe, expect, it, vi } from 'vitest'
import api from './client'
import { getPreferences, updatePreferences } from './preferences'

describe('preferences client', () => {
  it('reads and writes /user/preferences', () => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({ data: { ui_language: null } })
    const put = vi.spyOn(api, 'put').mockResolvedValue({ data: { ui_language: 'de' } })
    void getPreferences()
    void updatePreferences({ ui_language: 'de' })
    expect(get).toHaveBeenCalledWith('/user/preferences', { signal: undefined })
    expect(put).toHaveBeenCalledWith('/user/preferences', { ui_language: 'de' })
    vi.restoreAllMocks()
  })
})

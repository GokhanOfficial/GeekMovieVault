import { describe, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { Manifest } from '../../api/admin'
import { ManifestProviders } from './ManifestProviders'

const manifest = (load_error: string, load_error_code?: string) =>
  ({
    id: '1',
    providers: [
      { id: 'provider-a', name: 'Provider A', filename: 'a.js', categories: [], formats: [], loaded: false, sha256: '', size_bytes: 0, load_error, load_error_code },
    ],
  }) as unknown as Manifest

describe('provider load errors', () => {
  it.each([
    ['reworded refusal', 'bundle_hash_changed'],
    ['bundle hash changed', undefined],
  ])('recognises a changed bundle from %s / %s', (error, code) => {
    render(<ManifestProviders manifest={manifest(error, code)} isBusy={() => false} onToggle={() => {}} />)
    screen.getByText('Paket özeti değişti, yüklenmedi')
  })
})

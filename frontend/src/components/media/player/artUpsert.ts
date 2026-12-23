import type Artplayer from 'artplayer'

export function upsertArtSetting(art: Artplayer | null, setting: Record<string, unknown> & { name: string }) {
  if (!art || art.isDestroy || !art.setting) return
  try {
    // Remove and re-add so ArtPlayer never retains a stale cached sub-panel
    // when async audio/subtitle selector lists grow after initial render.
    if (art.setting.find?.(setting.name)) {
      art.setting.remove?.(setting.name)
    }
    art.setting.add?.(setting as never)
  } catch {
    // Ignore if ArtPlayer instance is tearing down or mocked without full setting API.
  }
}

export function removeArtSetting(art: Artplayer | null, name: string) {
  if (!art || art.isDestroy || !art.setting) return
  try {
    if (art.setting.find?.(name)) {
      art.setting.remove?.(name)
    }
  } catch {
    // Ignore during teardown.
  }
}

/** (Re)registers a control; ArtPlayer throws on a duplicate name. */
export function upsertArtControl(art: Artplayer | null, control: Parameters<Artplayer['controls']['add']>[0] & { name: string }) {
  if (!art || art.isDestroy || !art.controls) return
  removeArtControl(art, control.name)
  try {
    art.controls.add?.(control)
  } catch {
    // Instance is tearing down.
  }
}

export function removeArtControl(art: Artplayer | null, name: string) {
  if (!art || art.isDestroy || !art.controls) return
  try {
    if (name in art.controls) art.controls.remove?.(name)
  } catch {
    // Not registered.
  }
}

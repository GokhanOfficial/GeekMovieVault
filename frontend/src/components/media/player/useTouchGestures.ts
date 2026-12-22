import { useEffect, type RefObject } from 'react'
import type Artplayer from 'artplayer'
import { t } from '../../../i18n/core'

const IGNORE_TOUCH_SELECTOR =
  '.art-bottom, .art-controls, .art-setting, .art-contextmenus, .gmv-tracks, .gmv-next, .gmv-skip, button, input'

/**
 * Strict custom mobile touch gestures:
 *  1. Left 33% double-tap: -10s + notice '-10 sn'
 *  2. Right 33% double-tap: +10s + notice '+10 sn'
 *  3. Center 34% double-tap: play/pause toggle
 *  4. Right 35% vertical drag: smoothly adjust volume (0..1) + preventDefault + notice 'Ses: XX%'
 *  5. Horizontal swipe anywhere: NO-OP (no swipe-to-seek)
 *  6. Left-side vertical swipe: NO-OP (no brightness control)
 */
export function useTouchGestures(
  surfaceRef: RefObject<HTMLDivElement | null>,
  artRef: RefObject<Artplayer | null>,
  resetKey: unknown,
) {
  useEffect(() => {
    const surfaceEl = surfaceRef.current
    if (!surfaceEl) return

    let active = false
    let startX = 0
    let startY = 0
    let relX = 0.5
    let startVolume = 1
    let rectHeight = 300
    let moved = false
    let mode: 'pending' | 'volume' | 'ignored' = 'pending'
    let lastTap: { time: number; zone: 'left' | 'center' | 'right' } | null = null

    const isIgnoredTarget = (target: EventTarget | null): boolean => {
      if (!target || typeof (target as Element).closest !== 'function') return false
      return (target as Element).closest(IGNORE_TOUCH_SELECTOR) !== null
    }

    const onTouchStart = (e: TouchEvent) => {
      if (e.touches.length !== 1) {
        active = false
        return
      }
      if (isIgnoredTarget(e.target)) {
        active = false
        return
      }
      const art = artRef.current
      if (!art || art.isDestroy) return
      const rect = surfaceEl.getBoundingClientRect()
      if (rect.width <= 0 || rect.height <= 0) return

      const touch = e.touches[0]
      active = true
      startX = touch.clientX
      startY = touch.clientY
      relX = (touch.clientX - rect.left) / rect.width
      startVolume = typeof art.volume === 'number' && Number.isFinite(art.volume) ? art.volume : 1
      rectHeight = rect.height
      moved = false
      mode = 'pending'
    }

    const onTouchMove = (e: TouchEvent) => {
      if (!active || e.touches.length !== 1) return
      const art = artRef.current
      if (!art || art.isDestroy) return

      const touch = e.touches[0]
      const dx = touch.clientX - startX
      const dy = touch.clientY - startY
      const absDx = Math.abs(dx)
      const absDy = Math.abs(dy)

      if (absDx > 8 || absDy > 8) {
        moved = true
      }

      if (mode === 'pending' && (absDx > 10 || absDy > 10)) {
        // Only right 35% vertical drag adjusts volume.
        // Horizontal swipes anywhere AND left-side vertical swipes do NOTHING.
        if (relX >= 0.65 && absDy > absDx) {
          mode = 'volume'
        } else {
          mode = 'ignored'
        }
      }

      if (mode === 'volume') {
        e.preventDefault()
        const sensitivity = Math.max(rectHeight * 0.6, 120)
        const delta = -dy / sensitivity
        const nextVolume = Math.max(0, Math.min(1, startVolume + delta))
        art.volume = Number(nextVolume.toFixed(2))
        if (art.notice) {
          art.notice.show = t('player.notice.volume', { percent: Math.round(nextVolume * 100) })
        }
      }
    }

    const onTouchEnd = (e: TouchEvent) => {
      if (!active) return
      const wasTap = !moved && mode === 'pending'
      const tapRelX = relX
      active = false

      if (!wasTap) {
        lastTap = null
        return
      }

      const art = artRef.current
      if (!art || art.isDestroy) return

      const zone: 'left' | 'center' | 'right' = tapRelX < 1 / 3 ? 'left' : tapRelX > 2 / 3 ? 'right' : 'center'
      const now = Date.now()

      if (lastTap && lastTap.zone === zone && now - lastTap.time <= 320) {
        lastTap = null
        e.preventDefault()
        const maxDuration = Number.isFinite(art.duration) && art.duration > 0 ? art.duration : Infinity
        if (zone === 'left') {
          art.currentTime = Math.max(0, Math.min(maxDuration, art.currentTime - 10))
          if (art.notice) art.notice.show = t('player.notice.seekBack')
        } else if (zone === 'right') {
          art.currentTime = Math.min(maxDuration, art.currentTime + 10)
          if (art.notice) art.notice.show = t('player.notice.seekForward')
        } else {
          art.toggle()
        }
      } else {
        lastTap = { time: now, zone }
      }
    }

    surfaceEl.addEventListener('touchstart', onTouchStart, { passive: true })
    surfaceEl.addEventListener('touchmove', onTouchMove, { passive: false })
    surfaceEl.addEventListener('touchend', onTouchEnd, { passive: false })

    return () => {
      surfaceEl.removeEventListener('touchstart', onTouchStart)
      surfaceEl.removeEventListener('touchmove', onTouchMove)
      surfaceEl.removeEventListener('touchend', onTouchEnd)
    }
  }, [surfaceRef, artRef, resetKey])
}

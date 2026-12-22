import { useEffect, useMemo, useRef, useState } from 'react'
import { Check, Minus, Plus, X } from 'lucide-react'
import type { SubtitleTrack } from '../../../api/media'
import {
  SUBTITLE_SIZES,
  groupSubtitles,
  type AudioTrackItem,
  type HlsSubtitleItem,
  type SubtitleLook,
} from './tracks'
import { useT } from '../../../i18n'

interface TrackPanelProps {
  audioTracks: AudioTrackItem[]
  currentAudioTrack: number
  onAudio: (id: number, label: string) => void
  embedded: HlsSubtitleItem[]
  external: SubtitleTrack[]
  selectedSubtitle: string
  onSubtitle: (key: string) => void
  /** Only addon subtitles can be shifted; the stream owns its own timing. */
  canShift: boolean
  offset: number
  onOffset: (offset: number) => void
  look: SubtitleLook
  onLook: (look: SubtitleLook) => void
  onClose: () => void
}

const OFFSET_STEP = 0.5
const OFFSET_LIMIT = 10

/** Everything about what you hear and read, in one place inside the player. */
export default function TrackPanel({
  audioTracks,
  currentAudioTrack,
  onAudio,
  embedded,
  external,
  selectedSubtitle,
  onSubtitle,
  canShift,
  offset,
  onOffset,
  look,
  onLook,
  onClose,
}: TrackPanelProps) {
  const rootRef = useRef<HTMLDivElement>(null)
  const t = useT()
  // `t` is not called here, but its identity changes with the language and the group names do too.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const groups = useMemo(() => groupSubtitles(embedded, external), [embedded, external, t])
  const activeGroup = groups.find((group) => group.choices.some((choice) => choice.key === selectedSubtitle))
  const [pickedGroup, setPickedGroup] = useState<string | null>(null)
  const group =
    groups.find((entry) => entry.id === pickedGroup) ??
    activeGroup ??
    groups.find((entry) => entry.id === 'tr') ??
    groups[0]

  // ArtPlayer listens for hotkeys on the document, so Space on a focused option
  // would also toggle playback. Native listener: React's own root sits above
  // the document listener's reach only by accident of mount order.
  useEffect(() => {
    const root = rootRef.current
    if (!root) return
    const stop = (event: KeyboardEvent) => {
      event.stopPropagation()
      if (event.key === 'Escape') onClose()
    }
    root.addEventListener('keydown', stop)
    return () => root.removeEventListener('keydown', stop)
  }, [onClose])

  useEffect(() => {
    rootRef.current?.focus({ preventScroll: true })
  }, [])

  return (
    <div ref={rootRef} className="gmv-tracks" role="dialog" aria-label="Ses ve altyazı" tabIndex={-1}>
      <button
        type="button"
        className="gmv-tracks-close"
        onClick={onClose}
        aria-label="Ses ve altyazı panelini kapat"
      >
        <X size={18} aria-hidden="true" />
      </button>

      <div className="gmv-tracks-columns">
        {audioTracks.length > 0 && (
          <section aria-label="Ses" className="gmv-tracks-audio">
            <h3>Ses</h3>
            <ul>
              {audioTracks.map((track) => (
                <li key={track.id}>
                  <Option
                    label={track.name}
                    active={track.id === currentAudioTrack}
                    onClick={() => onAudio(track.id, track.name)}
                  />
                </li>
              ))}
            </ul>
          </section>
        )}

        <section aria-label="Altyazı" className="gmv-tracks-subs">
          <h3>Altyazı</h3>
          {groups.length === 0 ? (
            <p className="gmv-tracks-empty">Bu yayın için altyazı bulunamadı.</p>
          ) : (
            <>
              <div className="gmv-tracks-langs" role="group" aria-label="Altyazı dili">
                {groups.map((entry) => (
                  <button
                    key={entry.id}
                    type="button"
                    aria-pressed={entry.id === group?.id}
                    onClick={() => setPickedGroup(entry.id)}
                  >
                    {entry.name} <span>{entry.choices.length}</span>
                  </button>
                ))}
              </div>
              <ul>
                <li>
                  <Option label="Kapalı" active={selectedSubtitle === ''} onClick={() => onSubtitle('')} />
                </li>
                {group?.choices.map((choice) => (
                  <li key={choice.key}>
                    <Option
                      label={choice.label}
                      detail={choice.detail}
                      active={selectedSubtitle === choice.key}
                      onClick={() => onSubtitle(choice.key)}
                    />
                  </li>
                ))}
              </ul>
            </>
          )}
        </section>
      </div>

      {selectedSubtitle !== '' && (
        <div className="gmv-tracks-look">
          {canShift && (
            <div className="gmv-field">
              <span>Gecikme</span>
              <div className="gmv-stepper">
                <button
                  type="button"
                  aria-label="Altyazıyı yarım saniye öne al"
                  disabled={offset <= -OFFSET_LIMIT}
                  onClick={() => onOffset(offset - OFFSET_STEP)}
                >
                  <Minus size={16} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  aria-label="Gecikmeyi sıfırla"
                  onClick={() => onOffset(0)}
                  disabled={offset === 0}
                >
                  {offset > 0 ? '+' : ''}
                  {offset.toLocaleString('tr-TR', { minimumFractionDigits: 1 })} sn
                </button>
                <button
                  type="button"
                  aria-label="Altyazıyı yarım saniye geciktir"
                  disabled={offset >= OFFSET_LIMIT}
                  onClick={() => onOffset(offset + OFFSET_STEP)}
                >
                  <Plus size={16} aria-hidden="true" />
                </button>
              </div>
            </div>
          )}
          <div className="gmv-field">
            <span>Boyut</span>
            <div className="gmv-segments" role="group" aria-label="Altyazı boyutu">
              {SUBTITLE_SIZES.map((size, index) => (
                <button
                  key={size.key}
                  type="button"
                  aria-label={size.label}
                  aria-pressed={look.size === size.key}
                  onClick={() => onLook({ ...look, size: size.key })}
                  style={{ fontSize: `${13 + index * 3}px` }}
                >
                  A
                </button>
              ))}
            </div>
          </div>
          <div className="gmv-field">
            <span>Zemin</span>
            <div className="gmv-segments" role="group" aria-label="Altyazı zemini">
              <button
                type="button"
                aria-pressed={look.background === 'shadow'}
                onClick={() => onLook({ ...look, background: 'shadow' })}
              >
                Gölge
              </button>
              <button
                type="button"
                aria-pressed={look.background === 'box'}
                onClick={() => onLook({ ...look, background: 'box' })}
              >
                Kutu
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

function Option({
  label,
  detail,
  active,
  onClick,
}: {
  label: string
  detail?: string
  active: boolean
  onClick: () => void
}) {
  return (
    <button type="button" className="gmv-option" aria-pressed={active} onClick={onClick}>
      <Check size={16} aria-hidden="true" />
      <span>
        {label}
        {detail && <small>{detail}</small>}
      </span>
    </button>
  )
}

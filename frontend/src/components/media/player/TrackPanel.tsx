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
import { formatNumber, useT } from '../../../i18n'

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
  // `t` is not passed in, but its identity changes with the language and the group names do too.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const groups = useMemo(() => groupSubtitles(embedded, external), [embedded, external, t])
  const activeGroup = groups.find((group) => group.choices.some((choice) => choice.key === selectedSubtitle))
  const [pickedGroup, setPickedGroup] = useState<string | null>(null)
  const group =
    groups.find((entry) => entry.id === pickedGroup) ??
    activeGroup ??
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
    <div ref={rootRef} className="gmv-tracks" role="dialog" aria-label={t('player.panel.title')} tabIndex={-1}>
      <button
        type="button"
        className="gmv-tracks-close"
        onClick={onClose}
        aria-label={t('player.panel.close')}
      >
        <X size={18} aria-hidden="true" />
      </button>

      <div className="gmv-tracks-columns">
        {audioTracks.length > 0 && (
          <section aria-label={t('player.panel.audio')} className="gmv-tracks-audio">
            <h3>{t('player.panel.audio')}</h3>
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

        <section aria-label={t('player.panel.subtitles')} className="gmv-tracks-subs">
          <h3>{t('player.panel.subtitles')}</h3>
          {groups.length === 0 ? (
            <p className="gmv-tracks-empty">{t('player.panel.noSubtitles')}</p>
          ) : (
            <>
              <div className="gmv-tracks-langs" role="group" aria-label={t('player.panel.subtitleLanguage')}>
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
                  <Option label={t('player.panel.off')} active={selectedSubtitle === ''} onClick={() => onSubtitle('')} />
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
              <span>{t('player.panel.delay')}</span>
              <div className="gmv-stepper">
                <button
                  type="button"
                  aria-label={t('player.panel.earlier')}
                  disabled={offset <= -OFFSET_LIMIT}
                  onClick={() => onOffset(offset - OFFSET_STEP)}
                >
                  <Minus size={16} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  aria-label={t('player.panel.resetDelay')}
                  onClick={() => onOffset(0)}
                  disabled={offset === 0}
                >
                  {t('player.panel.delayValue', {
                    value: `${offset > 0 ? '+' : ''}${formatNumber(offset, { minimumFractionDigits: 1 })}`,
                  })}
                </button>
                <button
                  type="button"
                  aria-label={t('player.panel.later')}
                  disabled={offset >= OFFSET_LIMIT}
                  onClick={() => onOffset(offset + OFFSET_STEP)}
                >
                  <Plus size={16} aria-hidden="true" />
                </button>
              </div>
            </div>
          )}
          <div className="gmv-field">
            <span>{t('player.panel.size')}</span>
            <div className="gmv-segments" role="group" aria-label={t('player.panel.sizeGroup')}>
              {SUBTITLE_SIZES.map((size, index) => (
                <button
                  key={size.key}
                  type="button"
                  aria-label={t(size.label)}
                  aria-pressed={look.size === size.key}
                  onClick={() => onLook({ ...look, size: size.key })}
                  style={{ fontSize: `${13 + index * 3}px` }}
                >
                  {t('player.panel.sizeSample')}
                </button>
              ))}
            </div>
          </div>
          <div className="gmv-field">
            <span>{t('player.panel.background')}</span>
            <div className="gmv-segments" role="group" aria-label={t('player.panel.backgroundGroup')}>
              <button
                type="button"
                aria-pressed={look.background === 'shadow'}
                onClick={() => onLook({ ...look, background: 'shadow' })}
              >
                {t('player.panel.shadow')}
              </button>
              <button
                type="button"
                aria-pressed={look.background === 'box'}
                onClick={() => onLook({ ...look, background: 'box' })}
              >
                {t('player.panel.box')}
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

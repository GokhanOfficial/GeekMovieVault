import type { ReactNode } from 'react'
import { cn } from '../lib/utils'

/** The folds of the curtain. Two periods that never line up read as cloth, one reads as stripes. */
const FOLDS =
  'repeating-linear-gradient(90deg, hsl(272 45% 4% / 0.85) 0, hsl(276 26% 17% / 0.5) 26px, hsl(272 34% 9% / 0.2) 55px, hsl(272 45% 4% / 0.85) 94px), ' +
  'repeating-linear-gradient(90deg, hsl(272 45% 4% / 0) 0, hsl(282 24% 22% / 0.45) 47px, hsl(272 45% 4% / 0.1) 83px, hsl(272 45% 4% / 0.6) 121px, hsl(272 45% 4% / 0) 149px)'

/** Specks the beam catches, as [left %, distance from the beam axis −1…1, radius px, opacity]. */
const DUST = [
  [12, 0.2, 1.2, 0.8],
  [18, -0.5, 0.8, 0.6],
  [24, 0.6, 1, 0.5],
  [29, -0.15, 1.6, 0.55],
  [34, 0.35, 0.9, 0.7],
  [39, -0.7, 1.1, 0.5],
  [44, 0.05, 1, 0.8],
  [49, 0.72, 1.7, 0.4],
  [53, -0.4, 0.8, 0.7],
  [58, 0.28, 1.2, 0.5],
  [63, -0.82, 1, 0.5],
  [67, -0.1, 1.9, 0.35],
  [72, 0.55, 0.9, 0.6],
  [77, -0.55, 1.3, 0.45],
  [82, 0.15, 1, 0.5],
  [87, 0.8, 1.4, 0.35],
  [91, -0.28, 0.9, 0.5],
] as const

/** Half the lens, so the beam leaves from its rim. */
const APEX_X = 'calc(var(--gutter) + 2.75rem)'
const BEAM_WIDE = `polygon(${APEX_X} calc(50% - 2.5rem), 100% 0, 100% 100%, ${APEX_X} calc(50% + 2.5rem))`
const CORE_WIDE = `polygon(${APEX_X} calc(50% - 1rem), 100% 24%, 100% 76%, ${APEX_X} calc(50% + 1rem))`
const BEAM_TALL = 'polygon(calc(100% - 4.5rem) 2rem, calc(100% - 1.5rem) 2rem, 100% 100%, 0 100%)'

interface ProjectorSceneProps {
  /** The projector runs while a request is in flight. */
  running: boolean
  aside?: ReactNode
  header: ReactNode
  children: ReactNode
}

/**
 * The brand mark at the size of a room: the lens on the left, its beam, and the
 * lit screen it lands on. The beam is clipped out of a box that shares the
 * screen's height, so it meets the screen's corners however tall the form is.
 */
export default function ProjectorScene({ running, header, aside, children }: ProjectorSceneProps) {
  return (
    <div className="relative isolate flex min-h-dvh flex-col overflow-hidden bg-[hsl(272_42%_5%)]">
      <div aria-hidden="true" className="pointer-events-none absolute inset-0 -z-10">
        <div className="absolute inset-0 opacity-40" style={{ backgroundImage: FOLDS }} />
        {/* The same cloth, lit: warm, and only where the screen throws light back. */}
        <div
          className="absolute inset-0 [--lit-x:50%] [--lit-y:52%] lg:[--lit-x:74%] lg:[--lit-y:50%]"
          style={{
            backgroundImage: `${FOLDS}, linear-gradient(hsl(330 30% 26%), hsl(20 40% 26%))`,
            backgroundBlendMode: 'multiply, normal, normal',
            maskImage:
              'radial-gradient(max(34rem, 46vw) max(34rem, 62vh) at var(--lit-x) var(--lit-y), black, transparent)',
            WebkitMaskImage:
              'radial-gradient(max(34rem, 46vw) max(34rem, 62vh) at var(--lit-x) var(--lit-y), black, transparent)',
          }}
        />
        <div className="absolute inset-x-0 bottom-0 h-1/3 bg-gradient-to-t from-[hsl(272_45%_4%)] to-transparent" />
      </div>

      <header className="gutter pt-6 lg:pt-8">{header}</header>

      <main className="mx-auto flex w-full max-w-[35rem] flex-1 flex-col justify-start pb-10 md:justify-center lg:max-w-none lg:pb-24">
        <div className="flex flex-col lg:flex-row lg:items-stretch">
          <div
            aria-hidden="true"
            className="relative z-10 h-28 shrink-0 animate-[fade-in_900ms_ease-out] lg:h-auto lg:flex-1"
          >
            {/* Blur sits on a parent: on the clipped box itself it would be clipped away with the rest. */}
            <div className="absolute inset-0 blur-[1.5px] lg:hidden">
              <div
                className="absolute inset-0 mx-4"
                style={{
                  clipPath: BEAM_TALL,
                  background: 'linear-gradient(to bottom, hsl(37 100% 72% / 0.62), hsl(37 100% 80% / 0.4))',
                }}
              />
            </div>
            <div className="absolute inset-0 hidden blur-[1.5px] lg:block">
              <div
                className="absolute inset-0"
                style={{
                  clipPath: BEAM_WIDE,
                  background:
                    'linear-gradient(to right, hsl(37 100% 71% / 0.6), hsl(37 100% 74% / 0.24) 50%, hsl(38 100% 80% / 0.36))',
                }}
              />
            </div>
            <div className="absolute inset-0 hidden blur-[14px] lg:block">
              <div
                className="absolute inset-0"
                style={{
                  clipPath: CORE_WIDE,
                  background:
                    'linear-gradient(to right, hsl(42 100% 86% / 0.75), hsl(40 100% 84% / 0.12) 65%, hsl(40 100% 84% / 0))',
                }}
              />
            </div>
            <div className="absolute inset-y-0 left-[calc(var(--gutter)+2.75rem)] right-0 hidden lg:block">
              {DUST.map(([left, axis, radius, opacity]) => (
                <span
                  key={left}
                  className="absolute rounded-full bg-[hsl(40_100%_90%)]"
                  style={{
                    left: `${left}%`,
                    // The beam opens with distance, so a speck's share of it does too.
                    top: `${50 + axis * left * 0.46}%`,
                    width: radius * 2,
                    height: radius * 2,
                    opacity,
                  }}
                />
              ))}
            </div>
            <Lens
              running={running}
              className="right-5 top-0 h-16 w-16 lg:left-[var(--gutter)] lg:right-auto lg:top-1/2 lg:h-[5.5rem] lg:w-[5.5rem] lg:-translate-y-1/2"
            />
          </div>

          <div className="px-4 lg:w-[31rem] 2xl:w-[35rem] lg:shrink-0 lg:px-0 lg:mr-[max(var(--gutter),7vw)]">
            {children}
          </div>
        </div>
        {aside}
      </main>
    </div>
  )
}

/** Glass in a dark barrel. The shutter only turns while the projector is working. */
function Lens({ running, className }: { running: boolean; className?: string }) {
  return (
    <span
      className={cn('absolute rounded-full', className)}
      style={{ boxShadow: '0 0 90px 18px hsl(37 100% 68% / 0.42)' }}
    >
      <svg viewBox="-60 -60 120 120" className="absolute -inset-[18%] h-[136%] w-[136%]">
        <defs>
          <radialGradient id="lens-glass" cx="0.5" cy="0.5" r="0.5">
            <stop offset="0" stopColor="hsl(48 100% 97%)" />
            <stop offset="0.34" stopColor="hsl(42 100% 84%)" />
            <stop offset="0.8" stopColor="hsl(37 100% 66%)" />
            <stop offset="1" stopColor="hsl(28 80% 44%)" />
          </radialGradient>
        </defs>
        <circle r="59" fill="hsl(272 42% 4%)" />
        <circle r="58" fill="none" stroke="hsl(37 90% 70%)" strokeOpacity="0.3" />
        <circle r="50" fill="none" stroke="hsl(37 90% 70%)" strokeOpacity="0.16" strokeWidth="5" />
        <circle r="43" fill="url(#lens-glass)" />
        <circle r="30" fill="none" stroke="hsl(30 90% 30%)" strokeOpacity="0.22" strokeWidth="1.5" />
        <path
          d="M-31-13A34 34 0 0 1-8-32"
          fill="none"
          stroke="#fff"
          strokeOpacity="0.75"
          strokeWidth="4"
          strokeLinecap="round"
        />
        {running && (
          <circle
            r="50"
            fill="none"
            stroke="hsl(42 100% 82%)"
            strokeWidth="5"
            strokeLinecap="round"
            strokeDasharray="62 252"
            className="animate-[spin_1.1s_linear_infinite]"
          />
        )}
      </svg>
    </span>
  )
}

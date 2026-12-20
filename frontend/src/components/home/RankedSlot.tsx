import type { ReactNode } from 'react'
import { cn } from '../../lib/utils'

/**
 * A poster leaning on its place in the list.
 *
 * The numeral is as tall as the poster and tucks behind it. The caption under
 * the poster is 3.3rem tall; the small offset is the font's own descent, so the
 * figure stands on the poster's bottom edge.
 */
export default function RankedSlot({ rank, children }: { rank: number; children: ReactNode }) {
  return (
    <li
      className={cn(
        'relative shrink-0 snap-start [--w:8.25rem] md:[--w:10.5rem] 2xl:[--w:11.5rem]',
        rank > 9 ? 'pl-[calc(var(--w)*0.98)]' : rank === 1 ? 'pl-[calc(var(--w)*0.44)]' : 'pl-[calc(var(--w)*0.6)]',
      )}
    >
      <span
        aria-hidden="true"
        className="pointer-events-none absolute bottom-[calc(3.3rem-var(--w)*0.075)] left-0 select-none font-display text-[calc(var(--w)*1.95)] font-black leading-[0.7] tracking-[-0.03em] text-foreground/35"
      >
        {rank}
      </span>
      <div className="relative w-[var(--w)]">{children}</div>
    </li>
  )
}

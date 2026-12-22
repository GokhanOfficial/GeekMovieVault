import type { ReactNode } from 'react'

const SLOT = '\u0000'

/** Puts markup where a translated sentence has its placeholder, wherever the language puts it. */
export function withNode(sentence: (slot: string) => string, node: ReactNode): ReactNode {
  const [before, after = ''] = sentence(SLOT).split(SLOT)
  return (
    <>
      {before}
      {node}
      {after}
    </>
  )
}

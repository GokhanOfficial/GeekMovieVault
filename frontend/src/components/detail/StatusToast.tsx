import { useEffect } from 'react'

interface StatusToastProps {
  message: string
  onClear: () => void
}

/** Says what an action did. The live region stays mounted so it is announced. */
export default function StatusToast({ message, onClear }: StatusToastProps) {
  useEffect(() => {
    if (message === '') return
    const timer = window.setTimeout(onClear, 5000)
    return () => window.clearTimeout(timer)
  }, [message, onClear])

  return (
    <div
      role="status"
      aria-live="polite"
      className="pointer-events-none fixed inset-x-4 bottom-[calc(5.5rem+env(safe-area-inset-bottom))] z-dialog flex justify-center md:bottom-8"
    >
      {message !== '' && (
        <p className="animate-fade-in-up rounded-full bg-popover px-5 py-3 text-sm font-medium shadow-panel">{message}</p>
      )}
    </div>
  )
}

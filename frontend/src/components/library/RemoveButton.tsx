import { X } from 'lucide-react'

/**
 * Removal control for an artwork card, in the art's free top-right corner.
 * Visible wherever a finger might need it, revealed on hover or focus
 * everywhere else.
 */
export default function RemoveButton({
  label,
  onClick,
  disabled,
}: {
  label: string
  onClick: () => void
  disabled?: boolean
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      aria-label={label}
      className="absolute right-0 top-0 z-10 flex h-11 w-11 items-center justify-center text-white disabled:opacity-50 md:opacity-0 md:transition-opacity md:group-hover:opacity-100 md:group-focus-within:opacity-100 [@media(hover:none)]:opacity-100"
    >
      {/* The target is 44px, the mark on the art is 32. */}
      <span className="flex h-8 w-8 items-center justify-center rounded-full bg-black/70 transition-colors hover:bg-black">
        <X className="h-4 w-4" aria-hidden="true" />
      </span>
    </button>
  )
}

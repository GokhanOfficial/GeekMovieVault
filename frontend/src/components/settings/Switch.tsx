import { cn } from '../../lib/utils'

interface SwitchProps {
  checked: boolean
  onCheckedChange: (checked: boolean) => void
  /** The accessible name. Any visible label next to it is decoration for the same words. */
  label: string
  disabled?: boolean
  className?: string
}

/**
 * A lamp: lit and to the right when on, hollow and to the left when off.
 *
 * `aria-disabled` rather than `disabled`, because every switch here locks itself
 * while its own request runs and a disabled button drops keyboard focus.
 */
export function Switch({ checked, onCheckedChange, label, disabled = false, className }: SwitchProps) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      aria-disabled={disabled || undefined}
      onClick={() => {
        if (!disabled) onCheckedChange(!checked)
      }}
      className={cn(
        'group inline-flex h-11 w-12 shrink-0 items-center justify-center rounded-full',
        disabled && 'cursor-wait opacity-50',
        className,
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          'flex h-[1.625rem] w-11 items-center rounded-full px-[3px] transition-colors',
          checked
            ? 'bg-primary/30 group-hover:bg-primary/40'
            : 'bg-foreground/[0.06] shadow-[inset_0_0_0_1px_hsl(var(--muted-foreground)/0.55)] group-hover:bg-foreground/10',
        )}
      >
        <span
          className={cn(
            'h-5 w-5 rounded-full transition-transform',
            checked
              ? 'translate-x-[1.125rem] bg-primary'
              : 'scale-[0.8] shadow-[inset_0_0_0_2.5px_hsl(var(--muted-foreground))]',
          )}
        />
      </span>
    </button>
  )
}

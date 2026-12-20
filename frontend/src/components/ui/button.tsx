import * as React from 'react'
import { cn } from '../../lib/utils'

export interface ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: 'default' | 'destructive' | 'outline' | 'secondary' | 'ghost' | 'link'
  size?: 'default' | 'sm' | 'lg' | 'icon'
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant = 'default', size = 'default', type = 'button', ...props }, ref) => {
    const variants = {
      default: 'bg-primary text-primary-foreground hover:bg-[hsl(37_100%_79%)]',
      destructive: 'bg-destructive/15 text-destructive hover:bg-destructive/25',
      outline: 'bg-transparent shadow-[inset_0_0_0_1px_hsl(var(--input))] hover:bg-foreground/10',
      secondary: 'bg-foreground/10 text-foreground hover:bg-foreground/[0.17]',
      ghost: 'text-foreground/80 hover:bg-foreground/10 hover:text-foreground',
      link: 'text-primary underline-offset-4 hover:underline',
    }
    const sizes = {
      default: 'min-h-11 px-5 py-2',
      sm: 'min-h-10 px-3.5 text-sm',
      lg: 'min-h-[3.25rem] px-7 text-base',
      icon: 'h-11 w-11',
    }
    return (
      <button
        // Defaults to type="button": HTML defaults to "submit", so any Button
        // dropped inside a form submitted the form by accident.
        type={type}
        className={cn(
          'inline-flex items-center justify-center whitespace-nowrap rounded-full text-sm font-semibold transition-colors disabled:pointer-events-none disabled:opacity-50',
          variants[variant],
          sizes[size],
          className
        )}
        ref={ref}
        {...props}
      />
    )
  }
)
Button.displayName = 'Button'

export { Button }

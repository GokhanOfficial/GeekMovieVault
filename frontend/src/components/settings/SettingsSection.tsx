import type { ReactNode } from 'react'

/** Title and reason on the left, controls on the right; stacked below `lg`. */
export function SettingsSection({
  id,
  title,
  description,
  children,
}: {
  id: string
  title: string
  description?: ReactNode
  children: ReactNode
}) {
  return (
    <section
      aria-labelledby={id}
      className="grid gap-x-12 gap-y-6 border-t border-border/70 py-10 lg:grid-cols-[minmax(13rem,19rem)_minmax(0,56rem)] lg:py-14 xl:gap-x-20"
    >
      <div>
        <h2 id={id} className="section-title">
          {title}
        </h2>
        {description && <div className="mt-3 max-w-[44ch] text-sm text-muted-foreground">{description}</div>}
      </div>
      <div className="min-w-0">{children}</div>
    </section>
  )
}

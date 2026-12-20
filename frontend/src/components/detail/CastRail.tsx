import type { CastMember } from '../../api/media'
import { tmdbSize } from '../../lib/image'
import { characterLabel } from './detailCopy'
import Rail from './Rail'

function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part.charAt(0).toLocaleUpperCase('tr-TR'))
    .join('')
}

export default function CastRail({ cast }: { cast: CastMember[] }) {
  if (cast.length === 0) return null
  return (
    <Rail title="Oyuncular">
      {cast.map((member) => (
        <li key={`${member.id}-${member.order}`} className="w-28 shrink-0 md:w-36">
          <div className="aspect-[4/5] overflow-hidden rounded-art bg-foreground/[0.07]">
            {member.profile ? (
              <img
                src={member.profile}
                srcSet={`${tmdbSize(member.profile, 'w185')} 185w, ${tmdbSize(member.profile, 'h632')} 421w`}
                sizes="9rem"
                alt=""
                width={144}
                height={180}
                loading="lazy"
                decoding="async"
                className="h-full w-full object-cover object-[50%_20%]"
              />
            ) : (
              <span
                aria-hidden="true"
                className="flex h-full items-end p-3 font-display text-5xl font-bold leading-none text-foreground/25"
              >
                {initials(member.name)}
              </span>
            )}
          </div>
          <p className="mt-2.5 font-semibold leading-tight">{member.name}</p>
          {member.character && (
            <p className="mt-0.5 line-clamp-2 text-sm text-muted-foreground">{characterLabel(member.character)}</p>
          )}
        </li>
      ))}
    </Rail>
  )
}

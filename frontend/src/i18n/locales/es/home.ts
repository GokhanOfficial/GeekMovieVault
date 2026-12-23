import { plural } from '../../message'

export default {
  shelf: {
    top_rated: 'Mejor valorados',
    new_releases: 'Recién llegados',
    new_episodes: 'Nuevos episodios',
    anime: 'Anime',
    korean: 'Series coreanas',
  },
  rail: {
    previous: '{title}, elementos anteriores',
    next: '{title}, elementos siguientes',
  },
  episodeLabel: 'T{season} E{episode}',
  episodeName: 'Episodio {episode}',
  ratingLabel: 'Puntuación: {rating}',
  hero: { region: 'Destacado', picks: 'Títulos destacados' },
  goTo: { movie: 'Ir a la película', serie: 'Ir a la serie', anime: 'Ir al anime' },
  loadFailed: 'No se pudo cargar la página de inicio',
  checkConnection: 'Revisa tu conexión e inténtalo de nuevo.',
  empty: {
    title: 'La pantalla sigue vacía',
    degraded: 'La fuente de contenido no está disponible ahora mismo. En cuanto se actualice el catálogo aparecerá aquí.',
    none: 'No hay títulos para mostrar por ahora. Puedes explorar el archivo desde la sección Explorar.',
  },
  partial: 'Algunas fuentes de contenido no respondieron; la lista puede estar incompleta.',
  catalogs: {
    title: 'Catálogos',
    all: 'Todos los catálogos',
    search: 'Buscar género o tema',
    close: 'Cerrar',
    found: plural({
      one: '{count} catálogo encontrado',
      many: '{count} catálogos encontrados',
      other: '{count} catálogos encontrados',
    }),
    noMatch: 'No hay ningún catálogo llamado “{query}”.',
  },
  catalog: {
    back: 'Volver a destacados',
    moreFailed: 'No se pudo cargar más del catálogo.',
    more: 'Ver más',
    loadFailed: 'No se pudo cargar el catálogo',
    loadFailedHint: 'Revisa tu conexión e inténtalo de nuevo. Puede que el complemento no esté respondiendo ahora mismo.',
    emptyTitle: 'Este catálogo está vacío',
    emptyHint: 'El complemento no envió ningún título para este catálogo. Puedes elegir otro.',
  },
  catalogGroup: { lists: 'Listas', genres: 'Géneros', themes: 'Temas' },
} as const

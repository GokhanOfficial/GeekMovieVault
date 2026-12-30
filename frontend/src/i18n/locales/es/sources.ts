import { plural } from '../../message'

export default {
  auto: 'Automático',
  autoShort: 'Auto',
  notFound: 'No se encontraron fuentes para este título.',
  timedOut: 'Los proveedores no respondieron a tiempo. Inténtalo de nuevo.',
  timedOutNamed: 'Los proveedores no respondieron a tiempo ({providers}). Inténtalo de nuevo.',
  partial: 'Algunos proveedores no respondieron a tiempo. Inténtalo de nuevo para encontrar más fuentes.',
  partialNamed:
    'Algunos proveedores no respondieron a tiempo ({providers}). Inténtalo de nuevo para encontrar más fuentes.',
  download: {
    preparing: 'Preparando la descarga…',
    includesSubtitle: 'El archivo incluirá los subtítulos externos seleccionados. Podrás activarlos o desactivarlos.',
    without: 'Descargar sin subtítulos',
  },
  stream: {
    failed: 'No se pudieron obtener las fuentes. Inténtalo de nuevo.',
    failedLater: 'No se pudieron obtener las fuentes. Inténtalo de nuevo en unos minutos.',
    signIn: 'Debes iniciar sesión para ver las fuentes.',
    rateLimited: 'Demasiadas solicitudes. Inténtalo un poco más tarde.',
    unexpected: 'El servidor devolvió una respuesta inesperada.',
  },
  tokenFailed: 'No se pudo generar el enlace de reproductor: el servidor no devolvió el código de autorización. Inténtalo de nuevo.',
  panel: {
    title: 'Fuentes',
    hide: 'Ocultar fuentes',
    searching: 'Buscando fuentes. Esto puede tardar unos segundos.',
    filtered: plural({
      one: '{count} de {total} fuentes',
      many: '{count} de {total} fuentes',
      other: '{count} de {total} fuentes',
    }),
    found: plural({
      one: '{count} fuente encontrada',
      many: '{count} fuentes encontradas',
      other: '{count} fuentes encontradas',
    }),
    answered: plural({
      one: '{answered}/{count} proveedor respondió',
      many: '{answered}/{count} proveedores respondieron',
      other: '{answered}/{count} proveedores respondieron',
    }),
    filters: 'Filtrar fuentes',
    pickEpisode: 'Elige un episodio para ver sus fuentes.',
    signIn: 'Inicia sesión para ver las fuentes.',
    list: 'Lista de fuentes',
    noMatch: 'Ninguna fuente coincide con este filtro.',
    clearFilter: 'Limpiar filtro',
    pendingList: 'Proveedores pendientes de respuesta',
    pending: 'Esperando respuesta',
    pendingOne: 'Buscando',
    morePending: plural({
      one: 'y {count} proveedor más',
      many: 'y {count} proveedores más',
      other: 'y {count} proveedores más',
    }),
    headerNote:
      'El enlace directo no incluye datos de sesión específicos del proveedor. Si no se abre en un reproductor externo, prueba descargar el video.',
  },
  filter: {
    dub: 'Doblaje',
    sub: 'Subtítulos',
  },
  // Tracks specifically in Turkish (the source media's language, not the UI language).
  lang: {
    dub: 'Doblaje TR',
    sub: 'Subtítulos TR',
    dubSub: 'Doblaje / Sub. TR',
  },
  row: {
    play: 'Reproducir {source}',
    more: '{source}: descarga y enlace',
    downloadMkv: 'Descargar {source} (MKV)',
    downloadMkvTitle: 'Conserva todas las pistas de audio y subtítulos',
    downloadMp4: 'Descargar {source} en MP4',
    copyAria: 'Copiar enlace directo de {source}',
    copy: 'Enlace',
    playing: 'Reproduciendo',
    direct: 'Directo',
    audioSummary: 'Audio · {summary}',
    subtitleSummary: 'Subtítulos · {summary}',
    audioCount: plural({
      one: '{count} audio',
      many: '{count} audios',
      other: '{count} audios',
    }),
    subtitleCount: plural({
      one: '{count} subtítulo',
      many: '{count} subtítulos',
      other: '{count} subtítulos',
    }),
  },
  copy: {
    done: 'Copiado',
    failed: 'No se pudo copiar: {reason}',
    noLink: 'No se pudo obtener el enlace',
    emptyLink: 'El servidor no devolvió ningún enlace.',
  },
} as const

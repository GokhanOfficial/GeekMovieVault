// The short waiting page between an addon's card and the title's own page.
export default {
  documentTitle: {
    notFound: 'Título no encontrado',
    failed: 'No se pudo abrir el título',
    searching: 'Buscando título',
  },
  notFoundTitle: 'No encontrado en TMDB',
  notFoundHint: 'Este título no aparece en el catálogo de TMDB. Es posible que el complemento lo obtenga de otra fuente.',
  failedTitle: 'No se pudo abrir el título',
  noTitle: 'El complemento no devolvió información válida para esta tarjeta.',
  unreachable: 'No se puede acceder a este título ahora mismo. Revisa tu conexión e inténtalo de nuevo.',
  openingTitle: 'Abriendo título',
  matching: 'Buscando coincidencia en el catálogo de TMDB.',
  back: 'Volver al inicio',
} as const

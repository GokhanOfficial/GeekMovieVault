/** The account settings page. Connected services live in `integrations`. */
export default {
  language: {
    title: 'Idioma',
    description:
      'Elige el idioma de la interfaz y de los títulos, descripciones y géneros de películas y series (si falta una traducción, se muestra en inglés). Tu preferencia se guarda en tu cuenta y se aplica en todos tus dispositivos.',
    label: 'Idioma de la interfaz',
    saveFailed: 'No se pudo guardar el idioma. Inténtalo de nuevo.',
    loadFailed: 'No se pudo cargar el paquete de idioma seleccionado. Revisa tu conexión e inténtalo de nuevo.',
  },
  playback: {
    title: 'Audio y subtítulos',
    description:
      'Los títulos se abren en tus idiomas elegidos cuando están disponibles. Una elección manual en el reproductor siempre tiene prioridad.',
    groups: {
      movie: 'Películas',
      series: 'Series y anime',
    },
    audioPrimary: '1.er idioma de audio',
    audioSecondary: '2.º idioma de audio',
    subtitlePrimary: '1.er idioma de subtítulos',
    subtitleSecondary: '2.º idioma de subtítulos',
    none: 'Sin preferencia',
    subtitleHint: 'Si el audio ya está en tu idioma preferido de subtítulos, los subtítulos empiezan desactivados.',
    remember: 'Recordar mis elecciones',
    rememberDescription:
      'El audio y los subtítulos que elijas en el reproductor se recuerdan por título, para que el siguiente episodio o una reanudación se abran igual.',
    clear: 'Eliminar elecciones guardadas',
    clearConfirm: '¿Eliminar las elecciones de audio y subtítulos guardadas para todos los títulos?',
    clearAction: 'Eliminar',
    clearCancel: 'Cancelar',
    cleared: 'Elecciones guardadas eliminadas.',
    clearFailed: 'No se pudieron eliminar las elecciones guardadas. Inténtalo de nuevo.',
    saveFailed: 'No se pudo guardar la preferencia. Inténtalo de nuevo.',
    loadFailed: 'No se pudieron cargar las preferencias de reproducción. Inténtalo de nuevo.',
    retry: 'Reintentar',
  },
  documentTitle: 'Ajustes',
  title: 'Ajustes',
  connections: {
    title: 'Conexiones',
    description:
      'Sincroniza tu historial y tus listas con los servicios que usas. Tus claves se guardan solo para tu cuenta y nunca se muestran en pantalla. Los campos secretos que dejes vacíos conservan su valor guardado.',
    loadFailed: 'No se pudieron cargar tus conexiones. Inténtalo de nuevo.',
  },
  skip: {
    title: 'Saltar intros y créditos',
    description: 'De forma predeterminada aparece el botón “Saltar” en el reproductor. Las secciones que actives se saltarán automáticamente.',
    autoSkipIntro: 'Saltar intro automáticamente',
    autoSkipRecap: 'Saltar resumen automáticamente',
    autoSkipOutro: 'Saltar créditos automáticamente',
  },
  account: {
    title: 'Cuenta',
    description: 'Solo un administrador puede modificar estos datos.',
    displayName: 'Nombre visible',
    username: 'Nombre de usuario',
    twoFactor: 'Verificación en dos pasos',
    twoFactorTelegram: 'Activada con Telegram',
    twoFactorOff: 'Desactivada',
    memberSince: 'Miembro desde',
    memberSinceUnknown: 'Desconocido',
  },
  shortcuts: {
    title: 'Atajos de teclado',
    openSearch: 'Abrir búsqueda',
    moveResults: 'Moverse entre resultados',
    openResult: 'Abrir resultado seleccionado',
    close: 'Cerrar búsqueda o ventana abierta',
    or: 'o',
  },
} as const

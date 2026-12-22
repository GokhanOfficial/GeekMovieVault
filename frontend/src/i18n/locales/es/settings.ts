/** The account settings page. Connected services live in `integrations`. */
export default {
  language: {
    title: 'Idioma',
    description: 'Elige el idioma de la interfaz. Tu preferencia se guarda en tu cuenta y se aplica en todos tus dispositivos.',
    label: 'Idioma de la interfaz',
    saveFailed: 'No se pudo guardar el idioma. Inténtalo de nuevo.',
    loadFailed: 'No se pudo cargar el paquete de idioma seleccionado. Revisa tu conexión e inténtalo de nuevo.',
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

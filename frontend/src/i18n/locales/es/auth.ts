import { plural } from '../../message'

export default {
  logout: 'Cerrar sesión',
  login: {
    documentTitle: 'Iniciar sesión',
    sloganTop: 'Retoma justo',
    sloganBottom: 'donde lo dejaste',
    pendingTitle: 'Pendiente de aprobación',
    title: 'Iniciar sesión',
    pendingText: 'Un administrador debe aprobar tu cuenta antes de que puedas acceder al archivo.',
    text: 'Tus películas y series te esperan.',
    checkApproval: 'Comprobar estado de aprobación',
    withCasdoor: 'Iniciar sesión con Casdoor',
  },
  callback: {
    cancelled: 'Se canceló el inicio de sesión con Casdoor. Puedes intentarlo de nuevo.',
    expired: 'La solicitud de acceso caducó. Inicia sesión con Casdoor de nuevo.',
    failed: 'No se pudo completar el inicio de sesión con Casdoor. Inténtalo de nuevo.',
    email: 'Verifica tu correo electrónico en Casdoor para tu primer acceso e inténtalo de nuevo.',
    unavailable: 'No es posible iniciar sesión en este momento. Inténtalo más tarde.',
  },
  outage: {
    limitedTitle: 'Demasiadas solicitudes',
    unreachableTitle: 'No se puede conectar con el servidor',
    limitedDetail: 'Se enviaron demasiadas solicitudes en poco tiempo. Espera un momento e inténtalo de nuevo.',
    unreachableDetail: 'Hay un problema temporal en el sistema. Inténtalo de nuevo en unos minutos.',
    errorCode: 'Código de error:',
    noConnection: 'Sin conexión',
    // Concatenated directly after the status code without a separator.
    retryAfter: plural({
      one: ', inténtalo de nuevo en {count} segundo',
      many: ', inténtalo de nuevo en {count} segundos',
      other: ', inténtalo de nuevo en {count} segundos',
    }),
    retrying: 'Reintentando…',
  },
} as const

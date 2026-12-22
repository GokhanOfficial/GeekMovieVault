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
    // While the form is being prepared.
    opening: 'Preparando el inicio de sesión…',
    // Name of the tab list, for screen readers.
    methods: 'Método de acceso',
    tabs: { passkey: 'Llave de acceso', password: 'Contraseña' },
    passkeyText: 'Inicia sesión con tu huella, rostro o llave de seguridad.',
    passkeyUnavailable: 'Este navegador no admite llaves de acceso. Inicia sesión con tu contraseña.',
    withPasskey: 'Iniciar sesión con llave de acceso',
    identifier: 'Correo o usuario',
    password: 'Contraseña',
    submit: 'Iniciar sesión',
    // Shown to a signed-in viewer before changing security settings.
    confirmAccount: 'Introduce la contraseña de {account} para continuar.',
    // Second step: a code from an authenticator app, or a one-time recovery code.
    totpText: 'Introduce el código de 6 dígitos de tu app de autenticación.',
    totpLabel: 'Código de verificación',
    lookupText: 'Introduce uno de tus códigos de recuperación. Cada código sirve una sola vez.',
    lookupLabel: 'Código de recuperación',
    verify: 'Verificar',
    useLookup: 'Usar un código de recuperación',
    useTotp: 'Usar app de autenticación',
    switchAccount: 'Iniciar sesión con otra cuenta',
  },
  // Why a sign-in or an account change was refused, shown above the form.
  error: {
    generic: 'No se pudo completar la operación. Inténtalo de nuevo.',
    // The form was too old; a fresh one is already on screen.
    expired: 'El formulario caducó y se actualizó. Inténtalo de nuevo.',
    credentials: 'Correo, usuario o contraseña incorrectos.',
    noAccount: 'No se encontró ninguna cuenta con esos datos.',
    unverified: 'El correo electrónico de esta cuenta aún no está verificado.',
    locked: 'Esta cuenta está bloqueada o desactivada.',
    tooMany: 'Demasiados intentos. Espera un momento e inténtalo de nuevo.',
    unreachable: 'No se puede conectar con el servicio de acceso. Inténtalo más tarde.',
    // The browser did not send the new session cookie to this site.
    cookie: 'Iniciaste sesión, pero este sitio no recibió la cookie de sesión. Revisa los ajustes de cookies del navegador.',
    required: 'Este campo es obligatorio.',
    passkeyCancelled: 'Se canceló o agotó el tiempo de la verificación con llave de acceso.',
    passkeyUnknown: 'Esta llave de acceso no está registrada en ninguna cuenta.',
    totp: 'Código de verificación incorrecto. Inténtalo de nuevo.',
    lookup: 'Código de recuperación incorrecto.',
    lookupUsed: 'Este código de recuperación ya se usó.',
    passwordRefused: 'No se puede usar esta contraseña. Elige una más larga y difícil de adivinar.',
    passwordSimilar: 'La contraseña se parece demasiado a tu correo o nombre de usuario.',
    passwordShort: 'La contraseña es demasiado corta.',
    passwordLeaked: 'Esta contraseña aparece en filtraciones de datos conocidas. Elige otra.',
  },
  // A small bar over the page; what is playing goes on.
  session: {
    expired: 'Tu sesión terminó. Vuelve a iniciar sesión para continuar.',
    unreachable: 'No se puede conectar con el servidor. Podrás seguir donde lo dejaste en cuanto vuelva la conexión.',
    logoutFailed: 'No se pudo cerrar sesión; sigues conectado. Inténtalo más tarde.',
    signIn: 'Iniciar sesión',
    dismiss: 'Cerrar aviso',
  },
  // Account security on the settings page.
  security: {
    title: 'Seguridad de la cuenta',
    description: 'Gestiona tus llaves de acceso, tu contraseña y la verificación en dos pasos.',
    // Button, and link in the account menu.
    open: 'Cuenta y llaves de acceso',
    saved: 'Cambios guardados.',
    expired: 'El formulario caducó. Ábrelo de nuevo.',
    passkeys: 'Llaves de acceso',
    // A passkey without a name of its own.
    passkey: 'Llave de acceso',
    passkeyAdd: 'Agregar llave de acceso',
    passkeyRemove: 'Eliminar llave de acceso {name}',
    password: 'Contraseña',
    passwordNew: 'Nueva contraseña',
    passwordChange: 'Cambiar contraseña',
    totp: 'App de autenticación',
    totpText: 'Escanea el código QR con tu app de autenticación e introduce el código que muestra.',
    totpQr: 'Código QR para la app de autenticación',
    totpEnable: 'Activar',
    totpRemove: 'Quitar app de autenticación',
    codes: 'Códigos de recuperación',
    codesConfirm: 'Ya guardé estos códigos',
    codesReveal: 'Mostrar códigos',
    codesNew: 'Generar nuevos códigos',
    codesDisable: 'Desactivar códigos',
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

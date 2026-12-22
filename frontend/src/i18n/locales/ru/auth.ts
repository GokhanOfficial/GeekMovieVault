import { plural } from '../../message'

export default {
  logout: 'Выйти',
  login: {
    documentTitle: 'Вход',
    sloganTop: 'Продолжай с того места,',
    sloganBottom: 'где остановился',
    pendingTitle: 'Ожидание подтверждения',
    title: 'Войти',
    pendingText: 'Чтобы получить доступ к архиву, администратор должен подтвердить твой аккаунт.',
    text: 'Твои фильмы и сериалы уже ждут.',
    checkApproval: 'Проверить статус',
    // While the form is being prepared.
    opening: 'Подготовка входа…',
    // Name of the tab list, for screen readers.
    methods: 'Способ входа',
    tabs: { passkey: 'Ключ доступа', password: 'Пароль' },
    passkeyText: 'Войди по отпечатку пальца, лицу или ключу безопасности.',
    passkeyUnavailable: 'В этом браузере ключи доступа не поддерживаются. Войди с паролем.',
    withPasskey: 'Войти с ключом доступа',
    identifier: 'Почта или имя пользователя',
    password: 'Пароль',
    submit: 'Войти',
    // Shown to a signed-in viewer before changing security settings.
    confirmAccount: 'Чтобы продолжить, введи пароль от аккаунта {account}.',
    // Second step: a code from an authenticator app, or a one-time recovery code.
    totpText: 'Введи 6-значный код из приложения-аутентификатора.',
    totpLabel: 'Код подтверждения',
    lookupText: 'Введи один из резервных кодов. Каждый код работает один раз.',
    lookupLabel: 'Резервный код',
    verify: 'Подтвердить',
    useLookup: 'Использовать резервный код',
    useTotp: 'Использовать приложение-аутентификатор',
    switchAccount: 'Войти в другой аккаунт',
  },
  // Why a sign-in or an account change was refused, shown above the form.
  error: {
    generic: 'Не удалось выполнить действие. Попробуй ещё раз.',
    // The form was too old; a fresh one is already on screen.
    expired: 'Срок действия формы истёк, мы обновили её. Попробуй ещё раз.',
    credentials: 'Неверная почта, имя пользователя или пароль.',
    noAccount: 'Аккаунт с такими данными не найден.',
    unverified: 'Адрес почты этого аккаунта ещё не подтверждён.',
    locked: 'Этот аккаунт заблокирован или отключён.',
    tooMany: 'Слишком много попыток. Подожди немного и попробуй ещё раз.',
    unreachable: 'Сервис входа сейчас недоступен. Попробуй чуть позже.',
    // The browser did not send the new session cookie to this site.
    cookie: 'Вход выполнен, но сайт не получил сессию. Проверь настройки cookie в браузере.',
    required: 'Это поле обязательно.',
    passkeyCancelled: 'Проверка ключа доступа отменена или время ожидания истекло.',
    passkeyUnknown: 'Этот ключ доступа не привязан ни к одному аккаунту.',
    totp: 'Неверный код подтверждения. Попробуй ещё раз.',
    lookup: 'Неверный резервный код.',
    lookupUsed: 'Этот резервный код уже использован.',
    passwordRefused: 'Этот пароль не подходит. Выбери более длинный и сложный.',
    passwordSimilar: 'Пароль слишком похож на твою почту или имя пользователя.',
    passwordShort: 'Пароль слишком короткий.',
    passwordLeaked: 'Этот пароль встречался в известных утечках данных. Выбери другой.',
  },
  // A small bar over the page; what is playing goes on.
  session: {
    expired: 'Сессия завершилась. Войди снова, чтобы продолжить.',
    unreachable: 'Сервер недоступен. Как только связь вернётся, сможешь продолжить с того же места.',
    logoutFailed: 'Не удалось выйти — сессия всё ещё активна. Попробуй чуть позже.',
    signIn: 'Войти',
    dismiss: 'Закрыть уведомление',
  },
  // Account security on the settings page.
  security: {
    title: 'Безопасность аккаунта',
    description: 'Управляй ключами доступа, паролем и двухфакторной защитой.',
    // Button, and link in the account menu.
    open: 'Аккаунт и ключи доступа',
    saved: 'Изменения сохранены.',
    expired: 'Срок действия формы истёк. Открой её заново.',
    passkeys: 'Ключи доступа',
    // A passkey without a name of its own.
    passkey: 'Ключ доступа',
    passkeyAdd: 'Добавить ключ доступа',
    passkeyRemove: 'Удалить ключ доступа {name}',
    password: 'Пароль',
    passwordNew: 'Новый пароль',
    passwordChange: 'Сменить пароль',
    totp: 'Приложение-аутентификатор',
    totpText: 'Отсканируй QR-код в приложении-аутентификаторе и введи показанный код.',
    totpQr: 'QR-код для приложения-аутентификатора',
    totpEnable: 'Включить',
    totpRemove: 'Удалить приложение-аутентификатор',
    codes: 'Резервные коды',
    codesConfirm: 'Коды сохранены',
    codesReveal: 'Показать коды',
    codesNew: 'Создать новые коды',
    codesDisable: 'Отключить коды',
  },
  outage: {
    limitedTitle: 'Слишком много запросов',
    unreachableTitle: 'Сервер недоступен',
    limitedDetail: 'За короткое время отправлено слишком много запросов. Подожди немного и попробуй ещё раз.',
    unreachableDetail: 'Сейчас на сервере временный сбой. Попробуй через пару минут.',
    errorCode: 'Код ошибки:',
    noConnection: 'Нет подключения',
    // Directly follows the error status with no separator in JSX.
    retryAfter: plural({
      one: ', попробуй ещё раз через {count} секунду',
      few: ', попробуй ещё раз через {count} секунды',
      many: ', попробуй ещё раз через {count} секунд',
      other: ', попробуй ещё раз через {count} секунды',
    }),
    retrying: 'Пробуем…',
  },
} as const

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
    withCasdoor: 'Войти через Casdoor',
  },
  callback: {
    cancelled: 'Вход через Casdoor отменён. Можешь попробовать ещё раз.',
    expired: 'Время запроса на вход истекло. Войди через Casdoor заново.',
    failed: 'Не удалось завершить вход через Casdoor. Попробуй ещё раз.',
    email: 'Для первого входа подтверди адрес почты в Casdoor и попробуй ещё раз.',
    unavailable: 'Сейчас войти не получается. Попробуй чуть позже.',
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

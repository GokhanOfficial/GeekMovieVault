import { plural } from '../../message'

export default {
  heading: 'Избранное',
  record: 'Запись #{id}',
  loadFailed: 'Не удалось загрузить избранное. Проверь подключение и попробуй ещё раз.',
  removeFailed: 'Не удалось убрать из избранного. Попробуй ещё раз.',
  unreachable: 'Избранное недоступно',
  emptyTitle: 'В избранном пока пусто',
  emptyText: 'Нажми на сердечко на странице фильма или сериала, чтобы сохранить его сюда.',
  discover: 'Обзор',
  count: plural({
    one: '{count} тайтл',
    few: '{count} тайтла',
    many: '{count} тайтлов',
    other: '{count} тайтла',
  }),
  // {items} is `count` above; {count} is how many entries could not be resolved.
  countWithUnresolved: plural({
    one: '{items}, не распознана {count} запись',
    few: '{items}, не распознаны {count} записи',
    many: '{items}, не распознано {count} записей',
    other: '{items}, не распознано {count} записи',
  }),
  removeLabel: '{title} — убрать из избранного',
  unresolvedHeading: 'Записи, которые больше не открываются',
  unresolvedText: 'Они остались из старого архива и не найдены в текущем каталоге. Если ты уже добавил замену, их можно удалить.',
  confirmTitle: 'Убрать из избранного?',
  confirmText: 'Убрать «{title}» из избранного? Отменить это действие нельзя.',
  remove: 'Убрать',
  removing: 'Удаляем',
} as const

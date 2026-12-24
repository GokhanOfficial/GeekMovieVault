import { plural } from '../../message'

export default {
  shelf: {
    top_rated: 'Высокий рейтинг',
    new_releases: 'Новинки',
    new_episodes: 'Новые серии',
    anime: 'Аниме',
    korean: 'Дорамы',
  },
  rail: {
    previous: '{title} — предыдущие',
    next: '{title} — следующие',
  },
  episodeLabel: 'С{season} Э{episode}',
  episodeName: 'Серия {episode}',
  ratingLabel: 'Оценка {rating}',
  hero: { region: 'В фокусе', picks: 'Тайтлы в фокусе' },
  goTo: { movie: 'К фильму', serie: 'К сериалу', anime: 'К аниме' },
  loadFailed: 'Не удалось загрузить главную',
  checkConnection: 'Проверь подключение и попробуй ещё раз.',
  empty: {
    title: 'Экран пока пуст',
    degraded: 'Источник каталога сейчас недоступен. Когда он обновится, подборки появятся здесь.',
    none: 'Пока здесь нечего показать. Загляни в раздел «Обзор», чтобы полистать архив.',
  },
  partial: 'Часть источников не ответила — список может быть неполным.',
  catalogs: {
    title: 'Каталоги',
    all: 'Все каталоги',
    search: 'Жанр или тема',
    close: 'Закрыть',
    found: plural({
      one: 'Найден {count} каталог',
      few: 'Найдено {count} каталога',
      many: 'Найдено {count} каталогов',
      other: 'Найдено {count} каталога',
    }),
    noMatch: 'Каталога с названием «{query}» нет.',
  },
  catalog: {
    back: 'К подборкам',
    moreFailed: 'Не удалось загрузить следующую страницу каталога.',
    more: 'Ещё',
    loadFailed: 'Не удалось загрузить каталог',
    loadFailedHint: 'Проверь подключение и попробуй ещё раз. Возможно, расширение сейчас не отвечает.',
    emptyTitle: 'Этот каталог пока пуст',
    emptyHint: 'Расширение не вернуло ни одного тайтла. Попробуй выбрать другой каталог.',
  },
  catalogGroup: { lists: 'Списки', genres: 'Жанры', themes: 'Темы' },
} as const

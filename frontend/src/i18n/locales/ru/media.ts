import { plural } from '../../message'

/** Title cards and the "continue watching" shelf. */
export default {
  type: { movie: 'Фильм', serie: 'Сериал', anime: 'Аниме' },
  shelfTitle: { movie: 'Фильмы', serie: 'Сериалы', anime: 'Аниме', other: 'Каталог' },
  rating: 'оценка',
  noPoster: 'Нет постера',
  noImage: 'Нет изображения',
  openDetails: {
    movie: '{title} — открыть фильм',
    serie: '{title} — открыть сериал',
    anime: '{title} — открыть аниме',
  },
  continueWatching: {
    title: 'Продолжить просмотр',
    openLibrary: 'Открыть библиотеку',
    nextEpisode: 'Следующая серия',
    completed: 'Просмотрено',
    underMinute: 'Осталось меньше минуты',
    minutesLeft: plural({
      one: 'Осталась {count} мин',
      few: 'Осталось {count} мин',
      many: 'Осталось {count} мин',
      other: 'Осталось {count} мин',
    }),
    hoursLeft: plural({
      one: 'Остался {count} ч',
      few: 'Осталось {count} ч',
      many: 'Осталось {count} ч',
      other: 'Осталось {count} ч',
    }),
    hoursMinutesLeft: 'Осталось {hours} ч {minutes} мин',
    watched: 'Просмотрено {percent}%',
    progress: 'Прогресс просмотра: {title}',
    removeAria: '{title} — убрать из «Продолжить просмотр»',
    remove: 'Убрать из списка',
  },
} as const

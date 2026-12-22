import { plural } from '../../message'

/** Favourite films and series (a page of its own and a tab of the library). */
export default {
  heading: 'Meus favoritos',
  record: 'Registro #{id}',
  loadFailed: 'Não foi possível carregar os favoritos. Verifique sua conexão e tente novamente.',
  removeFailed: 'Não foi possível remover dos favoritos. Tente novamente.',
  unreachable: 'Não foi possível acessar seus favoritos',
  emptyTitle: 'Você ainda não tem favoritos',
  emptyText: 'Ao tocar no coração na página de um título, ele fica salvo aqui.',
  discover: 'Explorar',
  count: plural({
    one: '{count} título',
    many: '{count} títulos',
    other: '{count} títulos',
  }),
  // {items} is `count` above; {count} is how many entries could not be resolved.
  countWithUnresolved: plural({
    one: '{items}, {count} registro não encontrado',
    many: '{items}, {count} registros não encontrados',
    other: '{items}, {count} registros não encontrados',
  }),
  removeLabel: '{title} — remover dos favoritos',
  unresolvedHeading: 'Registros que não abrem mais',
  unresolvedText: 'Eles ficaram de um acervo antigo e não têm correspondência no catálogo atual. Se você já adicionou o novo título, pode removê-los.',
  confirmTitle: 'Remover dos favoritos?',
  confirmText: '{title} será removido dos seus favoritos. Esta ação não pode ser desfeita.',
  remove: 'Remover',
  removing: 'Removendo',
} as const

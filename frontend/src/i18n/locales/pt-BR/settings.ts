/** The account settings page. Connected services live in `integrations`. */
export default {
  language: {
    title: 'Idioma',
    description:
      'Escolha o idioma da interface e também dos títulos, descrições e gêneros de filmes e séries (quando não houver tradução, será usado o inglês). Sua preferência fica salva na sua conta e vale para todos os seus dispositivos.',
    label: 'Idioma da interface',
    saveFailed: 'Não foi possível salvar a preferência de idioma. Tente novamente.',
    loadFailed: 'Não foi possível carregar o pacote de idioma escolhido. Verifique sua conexão e tente novamente.',
  },
  playback: {
    title: 'Áudio e legendas',
    description:
      'Os títulos abrem nos idiomas escolhidos quando disponíveis. Uma escolha manual no player sempre tem prioridade.',
    groups: {
      movie: 'Filmes',
      series: 'Séries e animes',
    },
    audioPrimary: '1º idioma de áudio',
    audioSecondary: '2º idioma de áudio',
    subtitlePrimary: '1º idioma de legenda',
    subtitleSecondary: '2º idioma de legenda',
    none: 'Sem preferência',
    subtitleHint: 'Se o áudio já estiver no idioma preferido de legenda, as legendas começam desativadas.',
    remember: 'Lembrar minhas escolhas',
    rememberDescription:
      'O áudio e a legenda escolhidos no player ficam salvos por título, para que o próximo episódio ou a retomada abram do mesmo jeito.',
    clear: 'Excluir escolhas salvas',
    clearConfirm: 'Excluir as escolhas de áudio e legenda salvas para todos os títulos?',
    clearAction: 'Excluir',
    clearCancel: 'Cancelar',
    cleared: 'Escolhas salvas excluídas.',
    clearFailed: 'Não foi possível excluir as escolhas salvas. Tente novamente.',
    saveFailed: 'Não foi possível salvar a preferência. Tente novamente.',
    loadFailed: 'Não foi possível carregar as preferências de reprodução. Tente novamente.',
    retry: 'Tentar novamente',
  },
  documentTitle: 'Configurações',
  title: 'Configurações',
  connections: {
    title: 'Conexões',
    description:
      'Sincronize seu histórico e suas listas com os serviços que você usa. Suas chaves ficam salvas apenas na sua conta e nunca aparecem na tela. Campos secretos deixados em branco mantêm o valor já salvo.',
    loadFailed: 'Não foi possível carregar suas conexões. Tente novamente.',
  },
  skip: {
    title: 'Pular intros e créditos',
    description: 'Por padrão, o botão “Pular” aparece no player. As partes que você ativar serão puladas automaticamente.',
    autoSkipIntro: 'Pular intro automaticamente',
    autoSkipRecap: 'Pular resumo automaticamente',
    autoSkipOutro: 'Pular créditos automaticamente',
  },
  account: {
    title: 'Conta',
    description: 'Apenas o administrador pode alterar estes dados.',
    displayName: 'Nome de exibição',
    username: 'Nome de usuário',
    twoFactor: 'Verificação em duas etapas',
    twoFactorTelegram: 'Ativada pelo Telegram',
    twoFactorOff: 'Desativada',
    memberSince: 'Membro desde',
    memberSinceUnknown: 'Desconhecido',
  },
  shortcuts: {
    title: 'Atalhos de teclado',
    openSearch: 'Abrir busca',
    moveResults: 'Navegar pelos resultados',
    openResult: 'Abrir resultado selecionado',
    close: 'Fechar busca ou janela aberta',
    or: 'ou',
  },
} as const

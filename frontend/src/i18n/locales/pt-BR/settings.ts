/** The account settings page. Connected services live in `integrations`. */
export default {
  language: {
    title: 'Idioma',
    description: 'Escolha o idioma da interface. Sua preferência fica salva na sua conta e vale para todos os seus dispositivos.',
    label: 'Idioma da interface',
    saveFailed: 'Não foi possível salvar a preferência de idioma. Tente novamente.',
    loadFailed: 'Não foi possível carregar o pacote de idioma escolhido. Verifique sua conexão e tente novamente.',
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

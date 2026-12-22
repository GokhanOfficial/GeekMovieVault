import { plural } from '../../message'

export default {
  logout: 'Sair',
  login: {
    documentTitle: 'Entrar',
    sloganTop: 'Continue exatamente',
    sloganBottom: 'de onde parou',
    pendingTitle: 'Aguardando aprovação',
    title: 'Entrar',
    pendingText: 'Um administrador precisa aprovar sua conta antes que você possa acessar o acervo.',
    text: 'Seus filmes e séries estão esperando por você.',
    checkApproval: 'Verificar status da aprovação',
    // While the form is being prepared.
    opening: 'Preparando o login…',
    // Name of the tab list, for screen readers.
    methods: 'Método de entrada',
    tabs: { passkey: 'Chave de acesso', password: 'Senha' },
    passkeyText: 'Entre com sua digital, reconhecimento facial ou chave de segurança.',
    passkeyUnavailable: 'Chaves de acesso não funcionam neste navegador. Entre com sua senha.',
    withPasskey: 'Entrar com chave de acesso',
    identifier: 'E-mail ou nome de usuário',
    password: 'Senha',
    submit: 'Entrar',
    // Shown to a signed-in viewer before changing security settings.
    confirmAccount: 'Digite a senha de {account} para continuar.',
    // Second step: a code from an authenticator app, or a one-time recovery code.
    totpText: 'Digite o código de 6 dígitos do seu app autenticador.',
    totpLabel: 'Código de verificação',
    lookupText: 'Digite um dos seus códigos de recuperação. Cada código vale só uma vez.',
    lookupLabel: 'Código de recuperação',
    verify: 'Verificar',
    useLookup: 'Usar código de recuperação',
    useTotp: 'Usar app autenticador',
    switchAccount: 'Entrar com outra conta',
  },
  // Why a sign-in or an account change was refused, shown above the form.
  error: {
    generic: 'Não foi possível concluir a ação. Tente novamente.',
    // The form was too old; a fresh one is already on screen.
    expired: 'O formulário expirou e foi atualizado. Tente novamente.',
    credentials: 'E-mail, nome de usuário ou senha incorretos.',
    noAccount: 'Nenhuma conta encontrada com esses dados.',
    unverified: 'O e-mail desta conta ainda não foi confirmado.',
    locked: 'Esta conta está bloqueada ou desativada.',
    tooMany: 'Muitas tentativas. Aguarde um pouco e tente novamente.',
    unreachable: 'Não foi possível alcançar o serviço de login. Tente novamente em instantes.',
    // The browser did not send the new session cookie to this site.
    cookie: 'Você entrou, mas este site não recebeu a sessão. Verifique as configurações de cookies do navegador.',
    required: 'Este campo é obrigatório.',
    passkeyCancelled: 'A verificação por chave de acesso foi cancelada ou expirou.',
    passkeyUnknown: 'Esta chave de acesso não está cadastrada em nenhuma conta.',
    totp: 'Código de verificação incorreto. Tente novamente.',
    lookup: 'Código de recuperação incorreto.',
    lookupUsed: 'Este código de recuperação já foi usado.',
    passwordRefused: 'Esta senha não pode ser usada. Escolha uma mais longa e difícil de adivinhar.',
    passwordSimilar: 'A senha é parecida demais com seu e-mail ou nome de usuário.',
    passwordShort: 'A senha é curta demais.',
    passwordLeaked: 'Esta senha aparece em vazamentos de dados conhecidos. Escolha outra.',
  },
  // A small bar over the page; what is playing goes on.
  session: {
    expired: 'Sua sessão terminou. Entre novamente para continuar.',
    unreachable: 'Não foi possível conectar ao servidor. Quando a conexão voltar, você continua de onde parou.',
    logoutFailed: 'Não foi possível sair — sua sessão continua ativa. Tente novamente em instantes.',
    signIn: 'Entrar',
    dismiss: 'Fechar aviso',
  },
  // Account security on the settings page.
  security: {
    title: 'Segurança da conta',
    description: 'Gerencie suas chaves de acesso, sua senha e a verificação em duas etapas.',
    // Button, and link in the account menu.
    open: 'Conta e chaves de acesso',
    saved: 'Alterações salvas.',
    expired: 'O formulário expirou. Abra novamente.',
    passkeys: 'Chaves de acesso',
    // A passkey without a name of its own.
    passkey: 'Chave de acesso',
    passkeyAdd: 'Adicionar chave de acesso',
    passkeyRemove: 'Remover chave de acesso {name}',
    password: 'Senha',
    passwordNew: 'Nova senha',
    passwordChange: 'Alterar senha',
    totp: 'App autenticador',
    totpText: 'Escaneie o QR code com seu app autenticador e digite o código exibido.',
    totpQr: 'QR code para o app autenticador',
    totpEnable: 'Ativar',
    totpRemove: 'Remover app autenticador',
    codes: 'Códigos de recuperação',
    codesConfirm: 'Já salvei estes códigos',
    codesReveal: 'Mostrar códigos',
    codesNew: 'Gerar novos códigos',
    codesDisable: 'Desativar códigos',
  },
  outage: {
    limitedTitle: 'Muitas solicitações',
    unreachableTitle: 'Não foi possível conectar ao servidor',
    limitedDetail: 'Muitas solicitações foram enviadas em pouco tempo. Aguarde um pouco e tente novamente.',
    unreachableDetail: 'Há uma instabilidade temporária no sistema. Tente novamente em alguns minutos.',
    errorCode: 'Código de erro:',
    noConnection: 'Sem conexão',
    // Concatenated directly after the status code without a separator.
    retryAfter: plural({
      one: ', tente novamente em {count} segundo',
      many: ', tente novamente em {count} segundos',
      other: ', tente novamente em {count} segundos',
    }),
    retrying: 'Tentando novamente…',
  },
} as const

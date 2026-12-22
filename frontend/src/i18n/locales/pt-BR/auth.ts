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
    withCasdoor: 'Entrar com Casdoor',
  },
  callback: {
    cancelled: 'O login com Casdoor foi cancelado. Você pode tentar novamente.',
    expired: 'A solicitação de login expirou. Entre novamente com o Casdoor.',
    failed: 'Não foi possível concluir o login com Casdoor. Tente novamente.',
    email: 'Confirme seu e-mail no Casdoor para o primeiro acesso e tente novamente.',
    unavailable: 'Não é possível entrar no momento. Tente novamente em instantes.',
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

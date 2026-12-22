import { getLanguage } from '../i18n/core'

/**
 * Tells our own API which language to send catalogue text in. Read at request
 * time, so a language change applies to the very next request. Never send it to
 * another origin.
 */
export const languageHeader = () => ({ 'X-UI-Language': getLanguage() })

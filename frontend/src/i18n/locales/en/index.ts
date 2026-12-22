import type { Translation } from '../../message'
import type tr from '../tr'
import common from './common'
import nav from './nav'
import auth from './auth'
import errors from './errors'
import media from './media'
import genres from './genres'
import sources from './sources'
import home from './home'
import addon from './addon'
import live from './live'
import browse from './browse'
import search from './search'
import detail from './detail'
import library from './library'
import favorites from './favorites'
import settings from './settings'
import integrations from './integrations'
import admin from './admin'
import player from './player'

export default {
  common,
  nav,
  auth,
  errors,
  media,
  genres,
  sources,
  home,
  addon,
  live,
  browse,
  search,
  detail,
  library,
  favorites,
  settings,
  integrations,
  admin,
  player,
} satisfies Translation<typeof tr>

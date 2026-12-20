// Installs the module alias required by legacy extension bundles, and must be
// imported before any bundle is required.
//
// Some community bundles call `require("cheerio-without-node-native")`, a
// deprecated npm package with known bugs. Those bundles only use the ordinary
// cheerio API (`load(html)`, `$(selector).text()`, attribute reads), so
// aliasing the name onto real `cheerio` gives them a maintained implementation.
//
// Patching the resolver rather than creating a fake package in node_modules is
// deliberate: a node_modules entry would have to survive `npm ci` (which deletes
// anything not in the lockfile), and vendoring one would be redistributing a
// file that does not exist upstream any more.

import Module from 'node:module'
import { createRequire } from 'node:module'

const ALIAS = 'cheerio-without-node-native'
const TARGET = 'cheerio'

let installed = false

export function installCheerioAlias() {
  if (installed) return
  installed = true

  // Resolve the target once, with this file's own require, so the alias works
  // no matter which directory the bundle being loaded lives in.
  const requireFromHere = createRequire(import.meta.url)
  let targetPath
  try {
    targetPath = requireFromHere.resolve(TARGET)
  } catch (e) {
    throw new Error(
      `the provider bundles need "${TARGET}" but it is not installed (${e.message}). ` +
        'Run `npm ci` in sidecar/.'
    )
  }

  const original = Module._resolveFilename
  Module._resolveFilename = function resolveFilename(request, ...rest) {
    if (request === ALIAS) return targetPath
    return original.call(this, request, ...rest)
  }
}

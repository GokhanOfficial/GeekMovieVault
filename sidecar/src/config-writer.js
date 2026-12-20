// Writes the local `sidecar/config.json` that extension bundles read at startup.
//
// Extension bundles that embed a shared config loader probe relative paths
// (`<dir>/../config.json`, `<dir>/../../config.json`, `<dir>/config.json`) before
// falling back to fetching a remote config file or using a bundled default key.
//
// Two consequences, and this file exists to prevent both:
//
//   1. With no local file, a bundle can acquire an unexpected runtime network
//      dependency on an external config host. A local file keeps startup
//      self-contained.
//   2. Supplying `api_keys.tmdb` from the operator's environment ensures TMDB
//      requests use the operator's own key and can be rotated without rebuilding
//      or editing extension bundles.
//
// The file is written atomically (temp file + rename) because a partially
// written config.json could make a bundle fail JSON parsing at evaluation time.
//
// Content is exactly `{"api_keys":{"tmdb":"…"}}`, or `{}` when the key is empty.

import { open, readFile, rename, unlink } from 'node:fs/promises'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = dirname(fileURLToPath(import.meta.url))
const SIDECAR = resolve(HERE, '..')

export const CONFIG_PATH = join(SIDECAR, 'config.json')

/**
 * ensureProviderConfig makes sure the bundles will find a config file.
 *
 * Returns the path the bundles will actually read — always CONFIG_PATH, never
 * anything else. When PROVIDERS_CONFIG_OVERRIDE names an existing file, that
 * file's CONTENTS are copied to CONFIG_PATH; the override is not read in place.
 *
 * Reading it in place was the earlier design and it was inert: bundles look for
 * `config.json` next to their own directory, so an arbitrary path elsewhere was
 * never consulted by anything. Copying the contents keeps the operator escape
 * hatch (edit a file, restart, bundles see it) while the file the bundles read
 * stays one known path.
 */
export async function ensureProviderConfig({ env = process.env, log = console } = {}) {
  const override = (env.PROVIDERS_CONFIG_OVERRIDE || '').trim()
  let body
  let origin

  if (override) {
    const path = resolve(override)

    // Fail here rather than at the first provider call: an override path that
    // does not exist would otherwise leave the bundles to federate the config
    // over the network, which is the exact behaviour the override is supposed
    // to replace.
    try {
      body = await readFile(path, 'utf8')
    } catch (e) {
      throw new Error(`PROVIDERS_CONFIG_OVERRIDE=${path} is not readable: ${e.message}`)
    }
    try {
      JSON.parse(body)
    } catch (e) {
      throw new Error(`PROVIDERS_CONFIG_OVERRIDE=${path} is not valid JSON: ${e.message}`)
    }
    origin = `override ${path}`
  } else {
    const tmdb = (env.TMDB_API_KEY || '').trim()
    body = `${JSON.stringify(tmdb ? { api_keys: { tmdb } } : {})}\n`
    origin = tmdb
      ? 'api_keys.tmdb from the environment'
      : 'no api_keys (TMDB_API_KEY unset; bundles will use their bundled public key)'
  }

  // The temp name is in the same directory so the rename is atomic across the
  // same filesystem; a rename from /tmp into the project would be a copy on
  // many setups.
  const tmp = `${CONFIG_PATH}.${process.pid}.tmp`
  const fh = await open(tmp, 'w')
  try {
    await fh.writeFile(body, 'utf8')
    // Flush before rename: a rename is atomic with respect to readers of the
    // directory entry, not with respect to the data blocks, so without fsync a
    // crash can leave a correctly named, empty file.
    await fh.sync()
  } finally {
    await fh.close()
  }

  try {
    await rename(tmp, CONFIG_PATH)
  } catch (e) {
    // Leaving the temp file behind would make the next start's rename an
    // overwrite of nothing in particular; clean up and report the real error.
    await unlink(tmp).catch(() => {})
    throw e
  }

  // The key itself is never logged — only where the config came from. The whole
  // point of this file is to keep that value out of the image and out of logs.
  log.log(`provider config: wrote ${CONFIG_PATH} from ${origin}`)
  return CONFIG_PATH
}

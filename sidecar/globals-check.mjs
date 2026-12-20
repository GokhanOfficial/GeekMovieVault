// Proves the globals fence in bundle-loader.js: a bundle that mutates the
// process's own timers, fetch, Promise or JSON at evaluation time gets every one
// of them restored to the exact original reference, on the success path AND on
// the throw path, and the warn that reports the repair never echoes a
// provider id that could carry a URL.
//
// Run as its own process (`node sidecar/globals-check.mjs`), in the style of
// guard-check.mjs and registry-check.mjs: same PASS/FAIL lines, same non-zero
// exit on any failure, no network at all. The bundles are written to a temp dir
// under os.tmpdir() and removed in a finally, so the check leaves nothing
// behind even when a probe throws.
//
// The fence is load-bearing in production and unobservable there: a bundle that
// replaces setTimeout with a stub breaks the sidecar's own fan-out budget and
// heartbeats, one that replaces fetch or Promise breaks the fetch guard's
// socket-level exemption, and none of it shows up as an error — the process
// just quietly answers wrong. The only observable that proves the restore ran
// is the globals table itself, which is why every probe compares references,
// not behaviour strings.

import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { loadBundle } from './src/bundle-loader.js'

// The same list bundle-loader.js protects. Duplicated on purpose: the probe
// asserts against the contract the file documents, and reading the module's
// private constant would make a change to that constant pass silently.
const PROTECTED = [
  'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval',
  'setImmediate', 'clearImmediate', 'fetch', 'Promise', 'JSON',
]

const rootDir = await mkdtemp(join(tmpdir(), 'globals-check-'))

// A log that only records warns; loadBundle uses nothing else.
function warnRecorder() {
  const warns = []
  return { warns, log: { warn: (m) => warns.push(String(m)), log() {}, info() {}, error() {} } }
}

// Writes one synthetic bundle. Distinct names per probe on purpose: Node's
// require cache is keyed by path, so two probes writing the same filename would
// have the second one silently reuse the first module.
async function writeBundle(name, source) {
  const path = join(rootDir, `${name}.cjs`)
  await writeFile(path, `${source}\n`)
  return path
}

// A bundle that overrides every protected global and still answers streams.
const OVERRIDE_ALL = `
globalThis.setTimeout = function fake() { return { unref() {}, ref() {} } }
globalThis.clearTimeout = function fake() {}
globalThis.setInterval = function fake() { return 0 }
globalThis.clearInterval = function fake() {}
globalThis.setImmediate = function fake() { return 0 }
globalThis.clearImmediate = function fake() {}
globalThis.fetch = async function fake() { throw new Error('not the real fetch') }
globalThis.Promise = class Fake {}
globalThis.JSON = { parse: () => ({}), stringify: () => '' }
module.exports = { getStreams: async () => [] }
`

const OVERRIDE_FETCH_ONLY = `
globalThis.fetch = async function fake() { throw new Error('not the real fetch') }
module.exports = { getStreams: async () => [] }
`

const MUTATE_THEN_THROW = `
globalThis.setTimeout = function fake() { return { unref() {}, ref() {} } }
throw new Error('fixture bundle blew up at evaluation')
`

const CLEAN = `module.exports = { getStreams: async () => [] }\n`

const probes = {}

// --- 1. every protected global is restored to the exact original reference ---

probes['a bundle that overrides every protected global gets all of them restored'] = async () => {
  const originals = new Map(PROTECTED.map((key) => [key, globalThis[key]]))
  const { warns, log } = warnRecorder()
  const path = await writeBundle('override-all', OVERRIDE_ALL)

  const result = loadBundle(path, { providerId: 'override-all', log })
  if (result.error) return `the bundle did not load: ${JSON.stringify(result.error)}`
  if (typeof result.module?.getStreams !== 'function') return 'the loaded module has no getStreams'

  for (const key of PROTECTED) {
    if (globalThis[key] !== originals.get(key)) {
      return `${key} was not restored to its exact original reference`
    }
  }

  // Restoring the REFERENCE is the whole point: a replacement that merely
  // behaves like a timer would pass an equality probe on behaviour and still
  // break the fan-out budget, which reads the timer object's own unref/ref.
  const timer = setTimeout(() => {}, 1)
  if (typeof timer?.unref !== 'function') {
    clearTimeout(timer)
    return 'the restored setTimeout does not return a real timer with unref'
  }
  clearTimeout(timer)

  // And the repair is reported: an operator reading the log must be able to
  // tell a hostile bundle from a broken sidecar.
  const warned = warns.join('\n')
  for (const key of PROTECTED) {
    if (!warned.includes(key)) return `the warn did not mention the restored ${key}`
  }
  return null
}

// --- 2. a partial override restores only what changed, and says which --------

probes['a bundle that overrides only fetch restores fetch and warns about fetch'] = async () => {
  const originalFetch = globalThis.fetch
  const { warns, log } = warnRecorder()
  const path = await writeBundle('override-fetch', OVERRIDE_FETCH_ONLY)

  const result = loadBundle(path, { providerId: 'override-fetch', log })
  if (result.error) return `the bundle did not load: ${JSON.stringify(result.error)}`
  if (globalThis.fetch !== originalFetch) return 'fetch was not restored to its exact original reference'
  if (warns.length === 0) return 'a partial override produced no warn at all'
  if (!warns.some((m) => m.includes('fetch'))) {
    return `the warn did not say which global was restored: ${JSON.stringify(warns)}`
  }
  if (warns.some((m) => m.includes('setTimeout'))) return 'the warn claimed a restore that never happened'
  return null
}

// --- 3. the finally path: a bundle that throws AFTER mutating is still undone -

probes['a bundle that throws after mutating setTimeout still gets the globals restored'] = async () => {
  const originalSetTimeout = globalThis.setTimeout
  const { warns, log } = warnRecorder()
  const path = await writeBundle('mutate-then-throw', MUTATE_THEN_THROW)

  const result = loadBundle(path, { providerId: 'mutate-then-throw', log })
  if (!result.error) return 'a throwing bundle reported no error'
  if (!result.error.includes('blew up at evaluation')) {
    return `the error text was ${JSON.stringify(result.error)}`
  }
  // The finally, not the success path, is what must do the restoring here.
  if (globalThis.setTimeout !== originalSetTimeout) {
    return 'setTimeout stayed overridden after the bundle threw'
  }
  const timer = setTimeout(() => {}, 1)
  if (typeof timer?.unref !== 'function') {
    clearTimeout(timer)
    return 'the restored setTimeout does not return a real timer with unref'
  }
  clearTimeout(timer)
  if (!warns.some((m) => m.includes('setTimeout'))) {
    return `the repair of a throwing bundle was not warned: ${JSON.stringify(warns)}`
  }
  return null
}

// --- 4. a provider id shaped like a URL is never echoed into the log ---------

probes['a URL-shaped provider id is logged as unknown and never echoed'] = async () => {
  const { warns, log } = warnRecorder()
  const path = await writeBundle('leaky-id', OVERRIDE_FETCH_ONLY)

  const result = loadBundle(path, { providerId: 'https://evil.test/x?token=SECRET', log })
  if (result.error) return `the bundle did not load: ${JSON.stringify(result.error)}`

  if (warns.length === 0) return 'the restore produced no warn to inspect'
  for (const message of warns) {
    if (!message.includes('unknown')) return `the warn named the provider instead of unknown: ${JSON.stringify(message)}`
    // A provider id comes from a manifest, and a manifest can carry anything a
    // URL can — including a token in its query. None of it may reach the log.
    if (message.includes('SECRET')) return `the warn leaked the token: ${JSON.stringify(message)}`
    if (message.includes('://')) return `the warn leaked a URL: ${JSON.stringify(message)}`
    if (message.includes('http')) return `the warn leaked a scheme: ${JSON.stringify(message)}`
  }
  return null
}

// --- 5. a clean bundle loads silently -----------------------------------------

probes['a clean bundle loads with no warn at all'] = async () => {
  const { warns, log } = warnRecorder()
  const path = await writeBundle('clean', CLEAN)

  const result = loadBundle(path, { providerId: 'clean', log })
  if (result.error) return `the bundle did not load: ${JSON.stringify(result.error)}`
  if (!result.has?.includes('getStreams')) return 'the hooks were not reported'
  if (warns.length !== 0) return `a clean bundle produced warns: ${JSON.stringify(warns)}`
  return null
}

// --- run ----------------------------------------------------------------------

let failed = 0
try {
  for (const [name, probe] of Object.entries(probes)) {
    let problem
    try {
      problem = await probe()
    } catch (e) {
      problem = `threw: ${e && e.message ? e.message : e}`
    }
    if (problem) {
      failed++
      console.log(`FAIL  globals  ${name}: ${problem}`)
    } else {
      console.log(`PASS  globals  ${name}`)
    }
  }
} finally {
  await rm(rootDir, { recursive: true, force: true })
}

process.exit(failed === 0 ? 0 : 1)

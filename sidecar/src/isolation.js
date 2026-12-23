// What keeps an extension bundle inside this process.
//
// The SSRF guard in fetch-guard.js is JavaScript that wraps this process's own
// sockets. A bundle that starts another process or thread leaves it behind: a child
// has a fresh, unwrapped `net`. Wrapping child_process as well would only move the
// problem (process.binding and process.execve reach the same system calls), so the
// refusal comes from Node's Permission Model, which is enforced below JavaScript and
// cannot be granted back at run time. The flags are on the command line, in
// package.json "start" and in the Dockerfile CMD; this file checks that they are there.
//
// Node 24's Permission Model has no network scope, so outbound connections remain the
// job of fetch-guard.js. Operators who want a second barrier there need an egress rule
// on the container's network.

import { registerHooks } from 'node:module'

const SRC = new URL('./', import.meta.url).href

// Each of these runs code, or reaches system calls, outside the wrapped sockets.
const DENIED = ['child', 'worker', 'addon', 'wasi', 'inspector']

/**
 * assertProcessIsolation throws unless this process was started with the Permission
 * Model on and none of its escapes allowed. The entry point calls it before anything
 * else: a missing flag must stop the service, not silently run bundles unconfined.
 */
export function assertProcessIsolation(permission = process.permission) {
  if (!permission) {
    throw new Error('the Node Permission Model is off; start the sidecar with `npm start`')
  }
  const open = DENIED.filter((scope) => permission.has(scope))
  if (permission.has('fs.write', new URL('./isolation.js', SRC).pathname)) open.push('fs.write to src/')
  if (open.length) {
    throw new Error(`the sidecar must not be started with these permissions: ${open.join(', ')}`)
  }
}

let sealed = false

/**
 * sealOwnModules makes the sidecar's own source unreachable for everything loaded
 * after it. Without it a bundle can require fetch-guard.js and hand itself the
 * connect exemption that exists for the operator's allow-listed hosts.
 *
 * It judges where a request lands, never who asked: `createRequire` lets a bundle
 * claim any parent. That is also why it must run once all of our own modules are
 * loaded, i.e. right before the first bundle.
 */
export function sealOwnModules() {
  if (sealed) return
  sealed = true
  registerHooks({
    resolve(specifier, context, nextResolve) {
      const resolved = nextResolve(specifier, context)
      if (resolved.url.startsWith(SRC)) throw new Error('the sidecar source is not available to extensions')
      return resolved
    },
  })
}

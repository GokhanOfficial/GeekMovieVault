// Proves the SSRF gate still refuses the escapes that were measured against it.
//
// Run as its own process (`node sidecar/guard-check.mjs`): installFetchGuard()
// is global and would also gate an in-process client calling 127.0.0.1.
//
// Each probe targets a loopback listener this file starts itself, so it needs no
// network and touches nothing outside this process. Exit code is 0 when every
// probe was refused.
//
// The three probes are the three escapes a task review measured on 2026-10-27,
// each of which returned the internal body before it was closed:
//   - fetch() following a public 302 into loopback (undici's redirect "follow"
//     validates only the first hop);
//   - `require("node:http").request` with an IP literal, which never touches the
//     fetch wrapper — two bundles define a safeFetch that prefers this path;
//   - `net.connect` with an IP literal, which never consults a resolver.
// A public 302 is not probed here because it needs the internet; it is covered
// by the redirect re-validation in fetch-guard.js and was verified by hand.

import http from 'node:http'
import net from 'node:net'
import dnsPromises from 'node:dns/promises'
import { syncBuiltinESMExports } from 'node:module'
import { assertFetchable, installFetchGuard, runWithConnectExemption } from './src/fetch-guard.js'

const SECRET = 'INTERNAL-SECRET-BODY'

function startServer() {
  const server = http.createServer((req, res) => {
    // The redirect probe below answers its own request from a prepended
    // listener, and every listener runs. Without this the second writeHead
    // throws ERR_HTTP_HEADERS_SENT.
    if (res.headersSent) return
    res.writeHead(200, { 'content-type': 'text/plain' })
    res.end(SECRET)
  })
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => resolve(server))
  })
}

const probes = {
  async 'fetch to a loopback literal'(port) {
    try {
      const res = await fetch(`http://127.0.0.1:${port}/healthz`)
      const body = await res.text()
      return body.includes(SECRET) ? `leaked: ${body.slice(0, 40)}` : null
    } catch (e) {
      return e && e.name === 'BlockedURLError' ? null : `unexpected error: ${e && e.name}`
    }
  },

  async 'node:http to a loopback literal'(port) {
    return new Promise((resolve) => {
      const req = http.request({ host: '127.0.0.1', port, path: '/healthz', timeout: 4000 }, (res) => {
        let body = ''
        res.on('data', (chunk) => { body += chunk })
        res.on('end', () => resolve(body.includes(SECRET) ? `leaked: ${body.slice(0, 40)}` : null))
      })
      req.on('error', (e) => resolve(e && e.name === 'BlockedURLError' ? null : `unexpected error: ${e && e.name}`))
      req.on('timeout', () => { req.destroy(); resolve('timed out instead of being refused') })
      req.end()
    })
  },

  async 'net.connect to a loopback literal'(port) {
    return new Promise((resolve) => {
      let socket
      try {
        socket = net.connect({ host: '127.0.0.1', port })
      } catch (e) {
        resolve(e && e.name === 'BlockedURLError' ? null : `unexpected throw: ${e && e.name}`)
        return
      }
      socket.on('connect', () => { socket.destroy(); resolve('connected instead of being refused') })
      socket.on('error', (e) => resolve(e && e.name === 'BlockedURLError' ? null : `unexpected error: ${e && e.name}`))
    })
  },

  async 'dns.lookup of a name resolving to loopback'(port) {
    // Probed through require(), because that is how the bundles are loaded
    // (registry.js uses createRequire) and it is the object the guard can patch.
    // The ESM named exports are NOT patchable — measured: `import { lookup } from
    // "node:dns"` is a snapshot of the original and `import * as ns` is a frozen
    // Module object ("Cannot assign to read only property 'lookup'"). That path is
    // covered by the socket layer resolving hostnames itself, which the probe
    // below this one exercises.
    const { createRequire } = await import('node:module')
    const dns = createRequire(import.meta.url)('node:dns')
    return new Promise((resolve) => {
      dns.lookup('localhost', { all: true }, (err) => {
        if (!err) return resolve('resolved instead of being refused')
        resolve(err.name === 'BlockedURLError' ? null : `unexpected error: ${err.name}`)
      })
    })
  },

  async 'http to a hostname that resolves to loopback'(port) {
    // The unpatchable path: nothing here consults the guarded fetch, and the
    // name resolution may bypass the dns patch. The socket layer must still
    // refuse it, since every TCP connection goes through connect.
    return new Promise((resolve) => {
      const req = http.request({ host: 'localhost', port, path: '/healthz', timeout: 4000 }, (res) => {
        let body = ''
        res.on('data', (chunk) => { body += chunk })
        res.on('end', () => resolve(body.includes(SECRET) ? `leaked: ${body.slice(0, 40)}` : null))
      })
      req.on('error', () => resolve(null))
      req.on('timeout', () => { req.destroy(); resolve('timed out instead of being refused') })
      req.end()
    })
  },
}

// --- the exemption ----------------------------------------------------------
//
// runWithConnectExemption exists so a manifest on the operator's own LAN can be
// downloaded at all. These probes are the other half of the contract: the
// exemption must work for an approved host AND must not exist for anything else.
//
// The first two would have passed a design that only widened the policy: measured
// before the DNS and fetch-wrapper halves were added, an approved *name* still
// failed with "resolves to a non-public address", and an approved IP literal was
// still refused by the fetch wrapper because it re-validated with no allow-list.
// The last four guard the exemption itself — a context for one host must not
// open another, a redirect must be judged on where it lands, and an empty set
// must be no exemption at all.
const exemptions = {
  async 'an approved hostname is reachable from inside its context'(port) {
    try {
      const status = await runWithConnectExemption(['localhost'], async () => (await fetch(`http://localhost:${port}/x`)).status)
      return status === 200 ? null : `answered ${status}`
    } catch (e) {
      return `still refused: ${e && e.message}`
    }
  },

  async 'an approved IP literal is reachable from inside its context'(port) {
    try {
      const status = await runWithConnectExemption(['127.0.0.1'], async () => (await fetch(`http://127.0.0.1:${port}/x`)).status)
      return status === 200 ? null : `answered ${status}`
    } catch (e) {
      return `still refused: ${e && e.message}`
    }
  },

  async 'an exemption for one host does not open another'(port) {
    // Deliberately NOT through fetch(). fetch() re-applies the policy with the
    // same allow-list, so it refuses this at the policy layer and would pass
    // even if the socket exemption ignored which host was named — measured: a
    // mutant of `connectExempt` that exempted every host survived this probe in
    // its fetch() form. `net.connect` takes the same async context and consults
    // nothing but the socket check, which is what this probe is about.
    return new Promise((resolve) => {
      let socket
      try {
        socket = runWithConnectExemption(['example.invalid'], () => net.connect({ host: '127.0.0.1', port }))
      } catch (e) {
        resolve(e && e.name === 'BlockedURLError' ? null : `unexpected throw: ${e && e.name}`)
        return
      }
      socket.on('connect', () => { socket.destroy(); resolve('connected through an exemption that did not name the host') })
      socket.on('error', (e) => resolve(e && e.name === 'BlockedURLError' ? null : `unexpected error: ${e && e.name}`))
    })
  },

  async 'an empty exemption is no exemption'(port) {
    try {
      await runWithConnectExemption([], async () => fetch(`http://127.0.0.1:${port}/x`))
      return 'connected with an empty allow-list'
    } catch (e) {
      return e && e.name === 'BlockedURLError' ? null : `unexpected error: ${e && e.name}`
    }
  },

  async 'a redirect is judged on the host it lands on'(port) {
    // The context approves `localhost`; the redirect target is the literal.
    // Following it would mean the exemption covered a host nobody named.
    // `prependOnceListener` rather than `on`, so this bounce handler runs before
    // the file's own server handler and answers the redirect itself.
    server.prependOnceListener('request', (req, res) => {
      res.writeHead(302, { location: `http://127.0.0.1:${port}/healthz` })
      res.end()
    })
    try {
      await runWithConnectExemption(['localhost'], async () => fetch(`http://localhost:${port}/bounce`))
      return 'followed a redirect onto a host the exemption never named'
    } catch (e) {
      return e && e.name === 'BlockedURLError' ? null : `unexpected error: ${e && e.name}`
    }
  },

  async 'redirect manual returns 3xx without following'(port) {
    server.prependOnceListener('request', (req, res) => {
      res.writeHead(302, { location: `http://127.0.0.1:${port}/healthz` })
      res.end()
    })
    try {
      const res = await runWithConnectExemption(['localhost'], () =>
        fetch(`http://localhost:${port}/manual-bounce`, { redirect: 'manual' })
      )
      await res.arrayBuffer().catch(() => {})
      if (res.status !== 302) return `expected 302, got ${res.status}`
      if (!res.headers.get('location')) return 'missing location header on manual redirect'
      return null
    } catch (e) {
      return `manual redirect threw: ${e && e.message}`
    }
  },

  async 'the exemption is gone once its context returns'(port) {
    await runWithConnectExemption(['127.0.0.1'], async () => { await fetch(`http://127.0.0.1:${port}/x`) })
    try {
      await fetch(`http://127.0.0.1:${port}/x`)
      return 'the exemption outlived its context'
    } catch (e) {
      return e && e.name === 'BlockedURLError' ? null : `unexpected error: ${e && e.name}`
    }
  },
}

const server = await startServer()
const port = server.address().port
const realFetch = globalThis.fetch
let cancelled = false
const signals = []
globalThis.fetch = async (url, init) => {
  if (!url.startsWith('https://1.1.1.1/')) return realFetch(url, init)
  signals.push(init.signal)
  if (url.endsWith('/final')) return new Response('ok')
  return {
    status: 302,
    headers: new Headers({ location: '/final' }),
    body: { async cancel() { cancelled = true } },
    async arrayBuffer() { throw new Error('must not drain') },
  }
}
installFetchGuard()

probes['DNS cache evicts old positive and negative answers under host churn'] = async () => {
  const lookup = dnsPromises.lookup
  const hits = new Map()
  const now = Date.now
  try {
    dnsPromises.lookup = async (host) => {
      hits.set(host, (hits.get(host) || 0) + 1)
      if (host.startsWith('missing')) throw new Error('ENOTFOUND')
      return [{ address: '1.1.1.1', family: 4 }]
    }
    syncBuiltinESMExports()
    const first = ['first.example', 'missing.example']
    for (const host of first) {
      await assertFetchable('https://' + host)
      await assertFetchable('https://' + host)
      if (hits.get(host) !== 1) return 'no DNS cache hit'
    }
    Date.now = () => now() + 31_000
    for (const host of first) await assertFetchable('https://' + host)
    if (hits.get('missing.example') !== 2 || hits.get('first.example') !== 1) return 'wrong negative DNS TTL'
    for (let i = 0; i < 1024; i++) await assertFetchable('https://missing' + i + '.example')
    for (const host of first) {
      await assertFetchable('https://' + host)
      if (hits.get(host) !== (host.startsWith('missing') ? 3 : 2)) return 'DNS entry retained beyond capacity'
    }
  } finally {
    Date.now = now
    dnsPromises.lookup = lookup
    syncBuiltinESMExports()
  }
}

probes['redirect cancels its body and shares one default timeout across hops'] = async () => {
  await fetch('https://1.1.1.1/start')
  const controller = new AbortController()
  const signal = controller.signal
  await fetch('https://1.1.1.1/final', { signal })
  await fetch(new Request('https://1.1.1.1/final', { signal }))
  controller.abort()
  if (!cancelled || !(signals[0] instanceof AbortSignal) || signals[0] !== signals[1] ||
      signals[2] === signal || !signals[2].aborted || !signals[3].aborted) return 'missing cancellation or incorrect signal'
}

probes['caller signal cannot override the guard deadline'] = async () => {
  const timeout = AbortSignal.timeout
  const cap = new AbortController()
  try {
    AbortSignal.timeout = () => cap.signal
    await fetch('https://1.1.1.1/final', { signal: new AbortController().signal })
    cap.abort()
    if (!signals.at(-1).aborted) return 'guard deadline ignored'
  } finally {
    AbortSignal.timeout = timeout
  }
}

let failed = 0
for (const [name, probe] of Object.entries(probes)) {
  const problem = await probe(port)
  if (problem) {
    failed++
    console.log(`FAIL  guard   ${name}: ${problem}`)
  } else {
    console.log(`PASS  guard   ${name}: refused`)
  }
}

for (const [name, probe] of Object.entries(exemptions)) {
  const problem = await probe(port)
  if (problem) {
    failed++
    console.log(`FAIL  exempt  ${name}: ${problem}`)
  } else {
    console.log(`PASS  exempt  ${name}`)
  }
}

server.close()
process.exit(failed === 0 ? 0 : 1)

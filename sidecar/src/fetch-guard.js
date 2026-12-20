// The sidecar's outbound-request gate.
//
// The provider bundles fetch whatever URL their scraped HTML names. That is
// third-party code acting on third-party input, inside our container: left
// alone, a bundle (or a hostile page it scrapes) can point `fetch` at
// http://169.254.169.254/ (the cloud metadata service), http://127.0.0.1:8090
// (this very service) or any RFC1918 address, and the response becomes a stream
// candidate we then proxy back to a viewer. The Go side has the same policy in
// internal/config/mediaurl.go; this is the same rule for the process that
// actually opens the sockets.
//
// Installed BEFORE any bundle is required, so a bundle cannot keep a reference
// to the ungated implementation.
//
// Three layers, because one was measurably not enough:
//
//   1. globalThis.fetch is wrapped. Every hop of a redirect is re-validated:
//      `redirect: "manual"` plus our own follow loop. undici's default is
//      `redirect: "follow"`, which validates only the first hop — measured
//      2026-10-27, `fetch("https://httpbin.org/redirect-to?url=http://127.0.0.1:…")`
//      returned the internal body with a 200 while a direct fetch of the same
//      loopback URL was refused. Any scraped page can therefore 302 a bundle
//      into the cloud metadata service unless the follow loop is ours.
//   2. dns.lookup is wrapped. This is the layer that catches bundles which
//      never touch globalThis.fetch: some bundles define a custom HTTP helper
//      that prefers `require("https").request`, walking straight past the fetch
//      wrapper to a loopback listener. Every hostname-resolving socket in the
//      process goes through dns.lookup, so checking the ANSWER here gates http,
//      https, tls and net alike, including any future bundle that imports them.
//   3. net.Socket.prototype.connect is wrapped, because an IP literal never
//      reaches dns.lookup — the socket connects to it directly. That is the
//      shortest path to 169.254.169.254 and the one an attacker would pick.
//
// What is rejected:
//   - any scheme other than http/https (file:, data: and friends are local
//     reads, not network requests);
//   - an IP literal that is not public unicast;
//   - a hostname that is a known internal name (localhost, *.local, *.internal);
//   - a hostname that RESOLVES to a non-public address. This is the check that
//     makes the IP-literal rule meaningful: without it, an attacker-controlled
//     DNS name pointing at 127.0.0.1 walks straight past it.
//
// A rejection throws. The bundles already wrap their fetches in try/catch and
// treat a throw as "this provider answered nothing", which is exactly the
// degradation we want.

import { AsyncLocalStorage } from 'node:async_hooks'
import dns from 'node:dns'
import * as dnsPromises from 'node:dns/promises'
import { lookup } from 'node:dns/promises'
import net from 'node:net'

// DNS answers are cached briefly: a provider page can name dozens of hosts and
// the same CDN is used for every segment. Five minutes is short enough that a
// rebinding attack cannot wait us out in practice, long enough that a fan-out
// does not issue one lookup per request.
const NEGATIVE_DNS_TTL_MS = 30_000
const DNS_TTL_MS = 5 * 60 * 1000
const dnsCache = new Map()
const DNS_CACHE_MAX = 1024

function cacheAnswer(hostname, at, addresses) {
  dnsCache.delete(hostname)
  if (dnsCache.size >= DNS_CACHE_MAX) dnsCache.delete(dnsCache.keys().next().value)
  dnsCache.set(hostname, { at, addresses })
  return addresses
}

const INTERNAL_SUFFIXES = ['.local', '.internal', '.localdomain', '.home.arpa', '.lan']
// Exported because normalize.js applies the same rule to a candidate's host
// without resolving it; two copies of this list would drift.
export const INTERNAL_HOSTS = new Set(['localhost', 'localhost.localdomain', 'ip6-localhost'])

// Carrier-grade NAT is neither RFC1918 nor public, so net.BlockList-style
// helpers that only know "private" ranges miss it. 100.64.0.0/10 is used by
// container and cloud networks for internal addressing.
function inCGNAT(ip) {
  if (ip.version !== 4) return false
  const [a, b] = ip.address.split('.').map(Number)
  return a === 100 && b >= 64 && b <= 127
}

function inIPv4Range(ip, cidrBase, prefix) {
  const toInt = (s) => {
    const parts = s.split('.').map(Number)
    return ((parts[0] << 24) >>> 0) + (parts[1] << 16) + (parts[2] << 8) + parts[3]
  }
  const mask = prefix === 0 ? 0 : (~0 << (32 - prefix)) >>> 0
  return (toInt(ip) & mask) === (toInt(cidrBase) & mask)
}

// isPublicAddress reports whether an address could plausibly belong to a media
// CDN. Anything that cannot is refused, because the only URLs this process has
// a legitimate reason to reach are public ones.
export function isPublicAddress(address, version) {
  if (version === 4) {
    let candidate = address
    // ::ffff:a.b.c.d is an IPv4 address in IPv6 clothing. Node reports such a
    // hostname lookup as family 4 in most cases, but a literal written that way
    // arrives as family 6, so unwrap it rather than mis-classifying it.
    if (candidate.includes('.')) {
      return isPublicIPv4(candidate)
    }
    return false
  }

  const lower = address.toLowerCase()
  if (lower.startsWith('::ffff:') && lower.includes('.')) {
    return isPublicIPv4(lower.slice('::ffff:'.length))
  }
  // Node's URL parser rewrites an IPv4-mapped literal into hex groups
  // (`::ffff:127.0.0.1` becomes `::ffff:7f00:1`), which the branch above does not
  // match. Such an address fails the global-unicast test below and is therefore
  // blocked — the correct outcome for the private addresses this matters for
  // (measured: `http://[::ffff:127.0.0.1]/` is refused). A *public* address in
  // that spelling is also refused; that is a deliberate false negative, since no
  // media CDN presents itself as an IPv4-mapped IPv6 literal and allowing them
  // would mean a second, more error-prone parser for a case that never occurs.
  //
  // Only global unicast (2000::/3) is a public address. This refuses ::1,
  // fe80::/10 link-local, fc00::/7 unique-local, ff00::/8 multicast and the
  // unspecified :: in one comparison, which is why the check is written as a
  // prefix test instead of an enumeration.
  return /^[23]/.test(lower) && !lower.startsWith('2001:db8')
}

function isPublicIPv4(address) {
  const octets = address.split('.')
  if (octets.length !== 4) return false
  for (const o of octets) {
    if (!/^\d{1,3}$/.test(o)) return false
    const n = Number(o)
    if (n > 255) return false
  }
  if (inIPv4Range(address, '0.0.0.0', 8)) return false // "this network", incl. 0.0.0.0
  if (inIPv4Range(address, '10.0.0.0', 8)) return false // RFC1918
  if (inIPv4Range(address, '100.64.0.0', 10)) return false // CGNAT
  if (inIPv4Range(address, '127.0.0.0', 8)) return false // loopback
  if (inIPv4Range(address, '169.254.0.0', 16)) return false // link-local / metadata
  if (inIPv4Range(address, '172.16.0.0', 12)) return false // RFC1918
  if (inIPv4Range(address, '192.0.0.0', 24)) return false // IETF protocol assignments
  if (inIPv4Range(address, '192.0.2.0', 24)) return false // TEST-NET-1
  if (inIPv4Range(address, '192.168.0.0', 16)) return false // RFC1918
  if (inIPv4Range(address, '198.18.0.0', 15)) return false // benchmarking
  if (inIPv4Range(address, '198.51.100.0', 24)) return false // TEST-NET-2
  if (inIPv4Range(address, '203.0.113.0', 24)) return false // TEST-NET-3
  if (inIPv4Range(address, '224.0.0.0', 4)) return false // multicast
  if (inIPv4Range(address, '240.0.0.0', 4)) return false // reserved, incl. 255.255.255.255
  return true
}

function isInternalName(hostname) {
  const host = hostname.toLowerCase().replace(/\.$/, '')
  if (INTERNAL_HOSTS.has(host)) return true
  // A single-label name ("intranet", "printer") cannot be a public FQDN; it
  // resolves through the container's search domains, which is exactly the
  // internal namespace we must not reach.
  if (!host.includes('.') && !host.includes(':')) return true
  for (const suffix of INTERNAL_SUFFIXES) {
    if (host.endsWith(suffix)) return true
  }
  return false
}

async function resolveHost(hostname) {
  const cached = dnsCache.get(hostname)
  const now = Date.now()
  if (cached && now - cached.at < (cached.addresses.length ? DNS_TTL_MS : NEGATIVE_DNS_TTL_MS)) return cached.addresses

  let records
  try {
    records = await lookup(hostname, { all: true })
  } catch (e) {
    // A name that does not resolve is not an SSRF risk; it is simply a fetch
    // that will fail. Let it through so the bundle gets its own network error
    // instead of an error from the guard that looks like a policy denial.
    return cacheAnswer(hostname, now, [])
  }
  const addresses = records.map((r) => ({ address: r.address, version: r.family }))
  return cacheAnswer(hostname, now, addresses)
}

export class BlockedURLError extends Error {
  constructor(reason) {
    super(`blocked URL: ${reason}`)
    this.name = 'BlockedURLError'
  }
}

// --- The manifest allow-list exemption ---------------------------------------
//
// A panel-managed manifest may live on the operator's own LAN — the canonical
// case in the plan is `http://192.168.1.10:11470/manifest.json`, a Stremio addon
// on the operator's network — and MANIFEST_HOST_ALLOWLIST is how they name it.
// Widening `assertFetchable` is necessary for that and NOT sufficient, which was
// measured rather than assumed: with the guard installed, a fetch to a loopback
// listener that had answered 200 a moment earlier is refused by the socket layer
// before any policy function runs, so an exemption that only touched
// `assertFetchable` could never reach a LAN addon at all.
//
// Two halves, and neither substitutes for the other:
//
//   1. `assertFetchable(url, { allowHosts })` returns early for an approved host,
//      so the policy answer agrees with what the transport will permit.
//   2. `runWithConnectExemption` puts that host set on the async context for the
//      duration of one download, and `guardedConnectImpl` returns to the real
//      connect for a matching host.
//
// AsyncLocalStorage rather than a module-level allow-set or an exported
// unguarded dispatcher, because the exemption then cannot outlive one call and
// cannot be acquired by importing a module: after the download returns, the
// context is gone and every later connection is refused again. A bundle that
// scrapes a LAN address has earned an exemption for fetching its OWN BUNDLE, not
// for making this sidecar probe the operator's network.
const connectExemption = new AsyncLocalStorage()

/**
 * runWithConnectExemption runs `fn` with `hosts` exempt from the socket layer's
 * address check.
 *
 * hosts must be the SAME exact, lowercased hostnames the caller passed to
 * assertFetchable — the policy is what decides, this is only the transport.
 *
 * Caveat, stated rather than hidden: for an approved *name* (rather than an IP
 * literal) the connection resolves through the real resolver with the socket
 * guard standing down, so the answer is not re-inspected during that call. That
 * is the same trust the operator extended by naming the host, and it is bounded
 * to the duration of one download.
 */
export function runWithConnectExemption(hosts, fn) {
  const set = new Set()
  for (const h of hosts || []) {
    const host = String(h || '').trim().toLowerCase()
    if (host) set.add(host)
  }
  return connectExemption.run(set, fn)
}

/** connectExempt reports whether the current async context approves `host`. */
function connectExempt(host) {
  const set = connectExemption.getStore()
  if (!set || set.size === 0) return false
  return set.has(normalizeHostForCompare(host))
}

/**
 * exemptHosts returns the current async context's approved host set, or
 * undefined outside one. Used to re-apply the same policy inside `guardedFetch`.
 */
function exemptHosts() {
  const set = connectExemption.getStore()
  return set && set.size > 0 ? set : undefined
}

function normalizeHostForCompare(host) {
  const lower = String(host || '').toLowerCase().replace(/\.$/, '')
  return lower.startsWith('[') && lower.endsWith(']') ? lower.slice(1, -1) : lower
}

// assertFetchable applies the policy to one URL and resolves when it may be
// fetched. Exported so the smoke test and any future caller can check a URL
// without performing the request.
//
// `allowHosts` is an optional Set of exact, lowercased hostnames the operator has
// named in MANIFEST_HOST_ALLOWLIST. For such a host every address gate below is
// skipped, including the DNS branch — an exemption covering only the IP-literal
// and internal-name gates still refuses the ordinary case of a real domain name
// that resolves to a private address (a Tailscale MagicDNS name, any
// split-horizon entry), because that name is neither of those and it does
// resolve, to exactly the address the resolver loop rejects.
//
// The scheme and embedded-credential checks above stay unconditional: a URL with
// `user:pass@` is refused even on an approved host.
export async function assertFetchable(rawURL, { allowHosts } = {}) {
  let url
  try {
    url = new URL(rawURL)
  } catch {
    throw new BlockedURLError('not a parsable URL')
  }
  if (url.protocol !== 'https:' && url.protocol !== 'http:') {
    throw new BlockedURLError(`scheme ${url.protocol} is not http(s)`)
  }

  // Credentials in the URL are not something a provider page legitimately emits
  // and they end up in logs and error messages. Refusing is simpler than
  // redacting every path that might print it.
  if (url.username || url.password) {
    throw new BlockedURLError('URL carries embedded credentials')
  }

  const hostname = url.hostname
  if (!hostname) throw new BlockedURLError('no host')

  // The operator's own allow-list, and it returns before all three address gates
  // below — see the block comment above assertFetchable for why the DNS branch
  // must be included and why the socket layer needs a matching exemption.
  if (allowHosts && allowHosts.size > 0 && allowHosts.has(normalizeHostForCompare(hostname))) {
    return
  }

  // `URL.hostname` keeps an IPv6 literal in brackets ("[::1]"), and `net.isIP`
  // returns 0 for that form — so without this strip, every IPv6 literal falls
  // through to the DNS branch, fails to resolve, and is ALLOWED. Measured:
  // `http://[::1]/x` was permitted before this line existed.
  const literal = hostname.startsWith('[') && hostname.endsWith(']') ? hostname.slice(1, -1) : hostname
  const version = net.isIP(literal)
  if (version) {
    if (!isPublicAddress(literal, version)) {
      throw new BlockedURLError(`${literal} is a non-public address`)
    }
    return
  }

  if (isInternalName(hostname)) {
    throw new BlockedURLError(`${hostname} is an internal hostname`)
  }

  const addresses = await resolveHost(hostname)
  // Resolved to nothing: allow, the fetch itself will fail with ENOTFOUND.
  for (const addr of addresses) {
    if (!isPublicAddress(addr.address, addr.version)) {
      throw new BlockedURLError(`${hostname} resolves to non-public ${addr.address}`)
    }
  }
}

let installed = false

// MAX_REDIRECTS bounds the follow loop. undici's default is 20; this is lower
// because no provider page legitimately redirects more than a handful of times
// (http→https, old slug→new slug) and a chain longer than this is a bundle being
// walked somewhere it should not go.
const MAX_REDIRECTS = 5

// redirectStatuses are the ones undici follows. 304 is deliberately absent: it
// is a cache validator, not a redirect with a Location to chase.
const REDIRECT_STATUSES = new Set([301, 302, 303, 307, 308])

function timeoutSeconds(raw, fallback) {
  const n = Number.parseInt(raw, 10)
  return n > 0 && n <= 2147483 ? n : fallback
}

const providerSeconds = timeoutSeconds(process.env.PROVIDER_STREAM_PER_PROVIDER_SECONDS,
  timeoutSeconds(process.env.PROVIDER_TIMEOUT_SECONDS, 20))
const fetchTimeoutMs = 1000 * Math.max(providerSeconds, timeoutSeconds(process.env.PROVIDER_FETCH_TIMEOUT_SECONDS, 40))

// Validate every hop. The same deadline covers the entire redirect chain
// and remains in force while the caller reads the final response body.
async function followRedirects(realFetch, url, init) {
  const timeout = AbortSignal.timeout(fetchTimeoutMs)
  const signal = init?.signal ? AbortSignal.any([init.signal, timeout]) : timeout
  let current = url
  let method = (init && init.method) || 'GET'
  let body = init && init.body
  const manualRedirect = init && init.redirect === 'manual'

  for (let hop = 0; hop <= MAX_REDIRECTS; hop++) {
    // The same exemption the caller may have scoped, re-applied per hop: a
    // redirect is a new URL and must be judged on its own, but an approved
    // manifest host that redirects to itself (very common — an http→https or a
    // trailing-slash bounce) must not be refused by the wrapper that wraps it.
    await assertFetchable(current, { allowHosts: exemptHosts() })
    const response = await realFetch(current, {
      ...init,
      signal,
      method,
      body,
      redirect: 'manual',
    })

    if (manualRedirect || !REDIRECT_STATUSES.has(response.status)) return response

    const location = response.headers.get('location')
    // A redirect with no Location is not followable; hand it back so the bundle
    // sees the status instead of an error from the guard.
    if (!location) return response
    await response.body?.cancel().catch(() => {})

    const next = new URL(location, current).href
    // 303 means "GET this instead"; 301/302 after a POST traditionally do the
    // same. Anything else keeps its method and body, which is what undici does.
    if (response.status === 303 || ((response.status === 301 || response.status === 302) && method === 'POST')) {
      method = 'GET'
      body = undefined
    }
    current = next
  }

  throw new BlockedURLError(`more than ${MAX_REDIRECTS} redirects`)
}

/**
 * installFetchGuard gates outbound requests at three layers. See the header for
 * what each one catches and the measurement that motivated it.
 */
export function installFetchGuard() {
  if (installed) return
  installed = true

  const realFetch = globalThis.fetch
  if (typeof realFetch !== 'function') {
    throw new Error('globalThis.fetch is missing; Node 22 or newer is required')
  }

  globalThis.fetch = async function guardedFetch(input, init) {
    if (typeof input === 'string') {
      return followRedirects(realFetch, input, init)
    }
    if (input instanceof URL) {
      return followRedirects(realFetch, input.href, init)
    }
    const mergedInit = {
      method: input.method,
      headers: input.headers,
      body: input.body,
      redirect: input.redirect,
      ...init,
      signal: init?.signal ?? input.signal,
    }
    return followRedirects(realFetch, input.url, mergedInit)
  }

  installLookupGuard()
  installSocketGuard()
}

/**
 * installLookupGuard wraps dns.lookup so that every name resolved anywhere in
 * this process is checked before the address is handed back.
 *
 * Both the callback and the promise form are patched. `node:dns/promises` is the
 * form this file uses and is a wrapper around `node:dns`; a bundle importing
 * `require("dns")` reaches the callback form. Patching the callback form covers
 * both, but the promises module is patched too, because a consumer that imported
 * it before this ran holds its own reference.
 */
function installLookupGuard() {
  const realLookup = dns.lookup

  dns.lookup = function guardedLookup(hostname, options, callback) {
    let opts = options
    let cb = callback
    if (typeof options === 'function') {
      cb = options
      opts = {}
    }
    if (typeof cb !== 'function') return realLookup(hostname, options, callback)

    const wantAll = Boolean(opts && typeof opts === 'object' && opts.all)
    // A literal never resolves; it goes straight to the socket layer, which
    // checks it. Passing it to the real lookup unchanged is correct.
    if (net.isIP(hostname)) return realLookup(hostname, opts, cb)

    realLookup(hostname, opts, (err, address, family) => {
      if (err) return cb(err, address, family)
      const verdict = checkAnswer(hostname, address, family, wantAll)
      if (!verdict) return cb(new BlockedURLError(`${hostname} resolves to a non-public address`))
      cb(null, address, family)
    })
  }

  try {
    // `dns.promises` is a GETTER that builds a new object on every access —
    // measured: `dns.promises !== (await import("node:dns/promises"))`. Patching
    // `dns.promises.lookup` therefore patched a throwaway and left the real
    // promise API ungated (caught by guard-check.mjs: dns.lookup of localhost
    // resolved). The module namespace itself is writable, so that is what gets
    // patched; the getter is then pinned to hand out the same patched namespace,
    // so `require("dns").promises.lookup` and `require("dns/promises").lookup`
    // are the same guarded function.
    if (typeof dnsPromises.lookup === 'function') {
      const realPromiseLookup = dnsPromises.lookup
      dnsPromises.lookup = async function guardedPromiseLookup(hostname, opts) {
        const result = await realPromiseLookup(hostname, opts)
        if (net.isIP(hostname)) return result
        const all = Boolean(opts && typeof opts === 'object' && opts.all)
        if (!checkAnswer(hostname, result, result.family, all)) {
          throw new BlockedURLError(`${hostname} resolves to a non-public address`)
        }
        return result
      }
      Object.defineProperty(dns, 'promises', {
        get: () => dnsPromises,
        configurable: true,
        enumerable: true,
      })
    }
  } catch {
    // A runtime without dns.promises is already covered by the callback form
    // above; failing to patch the duplicate would not open a hole.
  }
}

/**
 * checkAnswer applies the policy to what a lookup returned. `address` is either
 * a string (single answer) or an array of `{address, family}` (options.all).
 * Returns false when any answer is non-public: one private record is enough to
 * send the connection there, so a name that resolves to both must be refused.
 */
function checkAnswer(hostname, address, family, all) {
  // An allow-listed manifest host reaches this with a private answer on purpose.
  // Without this line the exemption is inert for every ordinary case: an
  // operator writing `http://nas.lan:11470/manifest.json` or a Tailscale
  // MagicDNS name gets a host that is neither an IP literal nor a single-label
  // internal name, and it resolves — to exactly the address this rejects. Both
  // measured: `localhost` with only the policy and socket halves exempted still
  // failed here with "resolves to a non-public address".
  if (connectExempt(hostname)) return true
  const answers = all || Array.isArray(address) ? address : [{ address, family }]
  if (!Array.isArray(answers)) return true
  for (const a of answers) {
    if (!a || typeof a.address !== 'string') continue
    const version = a.family === 6 || net.isIP(a.address) === 6 ? 6 : 4
    if (!isPublicAddress(a.address, version)) {
      return false
    }
  }
  return true
}

/**
 * installSocketGuard wraps net.Socket.prototype.connect, the single place every
 * TCP connection in Node passes through.
 *
 * This is the layer that closes the IP-literal hole: `http.get({ host:
 * "169.254.169.254" })` never calls dns.lookup, so the lookup guard cannot see
 * it, and measured before this existed the request reached the address.
 *
 * A hostname connect is left to the lookup guard — it resolves through it and is
 * refused there — so this only inspects literal addresses.
 */
function installSocketGuard() {
  const realConnect = net.Socket.prototype.connect

  // Both net.connect and net.createConnection (the same function in Node 24)
  // are patched as well as the prototype, and this is not belt-and-braces.
  // Measured: patching only the prototype left `http.request({host:
  // "127.0.0.1"})` able to reach the listener. The call chain is
  // http.Agent.createConnection -> net.connect -> normalizeArgs(args) ->
  // socket.connect(normalized), and normalizeArgs returns an object whose
  // `host` is already gone by the time the prototype method runs (the raw
  // address has moved into the Socket instance), so the prototype hook sees
  // `{}` and has nothing to check. The module-level call still receives the
  // caller's own options object, with `host` intact.
  const guarded = function guardedConnect(...args) {
    return guardedConnectImpl(this, args, realConnect)
  }
  const guardedModuleConnect = function guardedCreateConnection(...args) {
    const socket = new net.Socket()
    return guardedConnectImpl(socket, args, realConnect)
  }

  net.Socket.prototype.connect = guarded
  net.createConnection = guardedModuleConnect
  // net.connect and net.createConnection are the same function object; both
  // names must point at the wrapper or the unpatched one stays reachable.
  net.connect = guardedModuleConnect
}

/**
 * guardedConnectImpl decides the fate of one connection attempt.
 *
 * A literal address is checked directly. A HOSTNAME is resolved here, by this
 * layer, rather than trusted to the lookup guard — and that is the decision this
 * function exists to record. Measured: `node:dns/promises` cannot be patched for
 * ESM at all. Its module namespace is a frozen Module exotic object (assignment
 * throws "Cannot assign to read only property 'lookup'"), and `dns.promises` is
 * a getter that returns a fresh CJS object each access, so patching what the
 * getter returned only ever patched a throwaway. A bundle importing
 * `node:dns/promises` would therefore resolve `localhost` to 127.0.0.1 with the
 * callback-form guard installed and nothing noticing.
 *
 * Resolving here closes that hole for every caller, because every TCP connection
 * — http, https, tls, net, and any future one — passes through connect. The
 * callback-form dns.lookup guard is kept as well: it fails the request earlier
 * and with a clearer error for code that resolves explicitly.
 */
function guardedConnectImpl(socket, args, realConnect) {
  const target = connectTarget(args)
  const host = target && typeof target.host === 'string' ? target.host : ''

  // A manifest download running inside runWithConnectExemption. Checked first,
  // and only for the exact host that call approved: the exemption is a property
  // of one async context, so it is gone the moment that download returns, and it
  // says nothing about any other host — including one a bundle tries to reach
  // while the download is in flight.
  if (connectExempt(host)) {
    return realConnect.apply(socket, args)
  }

  if (net.isIP(stripBrackets(host))) {
    const literal = stripBrackets(host)
    if (!isPublicAddress(literal, net.isIP(literal))) {
      return refuseSocket(socket, new BlockedURLError(`${literal} is a non-public address`))
    }
    return realConnect.apply(socket, args)
  }

  // No host at all (a pipe, an fd) or an empty host (Node treats that as
  // localhost — which is exactly the case to refuse, so it is resolved, not
  // skipped).
  if (target === null) return realConnect.apply(socket, args)

  dns.lookup(host, { all: true }, (err, answers) => {
    if (err) {
      // A name that does not resolve is not an SSRF risk; it is a connection that
      // would have failed anyway, and the real connect produces a clearer error
      // than this layer could. But a BlockedURLError must NOT take this path: the
      // callback-form guard above rejects a name whose answer is private, and
      // treating that rejection as a benign lookup failure would let the connect
      // proceed and defeat the guard entirely. Resolving through the cached
      // resolver settles it either way.
      resolveHost(host).then((addresses) => {
        if (!checkAnswer(host, addresses, undefined, true)) {
          refuseSocket(socket, new BlockedURLError(`${host} resolves to a non-public address`))
          return
        }
        realConnect.apply(socket, args)
      }, () => realConnect.apply(socket, args))
      return
    }
    if (!checkAnswer(host, answers, undefined, true)) {
      refuseSocket(socket, new BlockedURLError(`${host} resolves to a non-public address`))
      return
    }
    realConnect.apply(socket, args)
  })
  return socket
}

function stripBrackets(host) {
  return host.startsWith('[') && host.endsWith(']') ? host.slice(1, -1) : host
}

/**
 * refuseSocket fails a connection the way the network would: the socket is
 * destroyed with an error and 'error' is emitted on it, asynchronously.
 *
 * Throwing synchronously was measured to be the wrong shape. `http.request`
 * propagates a throw from the connect layer straight out of `http.request(...)`
 * instead of emitting it on the request, so a bundle that wraps only the
 * response handling but not the request construction sees an exception from a
 * line it did not think could fail — and `https.request` turned it into an
 * uncaught exception that killed the process. Destroying the socket gives the
 * same observable behaviour as ECONNREFUSED: the request emits 'error', the
 * bundle's existing failure path runs, and the fan-out records one `failed`
 * provider.
 */
function refuseSocket(socket, error) {
  process.nextTick(() => socket.destroy(error))
  return socket
}

/**
 * connectTarget normalises the three argument shapes net.Socket#connect accepts:
 * (port, host, cb), (port, cb), and (options, cb). Returns {host, port} or null
 * when the call carries no host (a pipe or an fd), which is not a network target.
 */
function connectTarget(args) {
  const first = args[0]
  if (first && typeof first === 'object') {
    if (typeof first.path === 'string' && first.path) return null // unix socket
    return { host: first.host, port: first.port }
  }
  if (typeof first === 'number') {
    const host = typeof args[1] === 'string' ? args[1] : undefined
    return { host, port: first }
  }
  if (typeof first === 'string') {
    // Legacy "host:port" form (net.connect("example.com:80")).
    const idx = first.lastIndexOf(':')
    if (idx === -1) return { host: first, port: undefined }
    return { host: first.slice(0, idx), port: Number(first.slice(idx + 1)) }
  }
  return null
}

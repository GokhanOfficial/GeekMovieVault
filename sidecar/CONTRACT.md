# Provider sidecar — wire contract

This is the contract between the Go API (`backend`) and the Node provider
sidecar in this directory. It is the single source of truth for the Go client:
if a brief, a plan or a comment disagrees with this file, this file wins.

The sidecar's job is narrow: run operator-configured provider bundles (and
Stremio HTTP stream addons) and answer four questions about them — which
providers loaded, what one provider's catalogue looks like, what one item's
metadata is, and which playable streams exist for a TMDB id (all at once, or
progressively as each provider settles). It holds no session, no database and
no cache. Every answer is derived from the configured providers at request time.

---

## General rules

| Rule | Value |
| --- | --- |
| Transport | HTTP/1.1, plain (the sidecar is reached over the compose network) |
| Request content type | `application/json`; bodies must be JSON objects |
| Response content type | `application/json; charset=utf-8`, except `POST /streams/stream` (`application/x-ndjson; charset=utf-8`) |
| Request body cap | 65 536 bytes → `413` |
| Response caching | `Cache-Control: no-store` on every response |
| Unknown path | `404 {"error":"not_found"}` |
| Known path, wrong method | `405 {"error":"method_not_allowed"}` + `Allow` header |
| Malformed / non-object JSON | `400 {"error":"bad_request","detail":"…"}` |

Error body shape is uniform:

```json
{"error": "<code>", "detail": "<human text, optional>"}
```

### Error codes

| `error` | Status | Meaning | Go client reaction |
| --- | --- | --- | --- |
| `not_found` | 404 | No such route | Bug. `ErrBadRequest`. |
| `method_not_allowed` | 405 | Route exists, verb does not | Bug. `ErrBadRequest`. |
| `bad_request` | 400 | Body missing, not JSON, or a required field is the wrong shape | `ErrBadRequest`. Do not retry. |
| `payload_too_large` | 413 | Body over 64 KiB | Bug. `ErrBadRequest`. |
| `provider_unavailable` | 404 | `provider` is unknown, failed to load, or lacks the hook the route needs | Not a transport failure. Do not retry; this provider cannot answer this question. |
| `timeout` | 504 | One provider exceeded its deadline | `ErrTimeout`. |
| `provider_error` | 502 | The bundle threw | Provider-specific failure; record and move on. `detail` is always the fixed string `"provider failed"` — the bundle's own message is logged here and never sent, since it embeds provider URLs with query tokens. |
| `internal_error` | 500 | Bug in the sidecar | `ErrUnavailable`. |
| *(no body)* | 502/503/504 from a proxy | Service down | `ErrUnavailable`. |

`/catalog`, `/streams` and `/streams/stream` are handled independently
and concurrently; there is no shared lock, and a slow fan-out does not delay
`/healthz`.

---

## `GET /healthz` → 200

```json
{
  "ok": true,
  "source": "panel",
  "generation": 3,
  "loaded": 2,
  "failed": 0,
  "syncing": false,
  "last_sync_at": "2026-10-28T04:50:26.255Z",
  "boot_id": "7c9e6679-7425-40de-944b-e07fc1f90ae7",
  "providers": [
    {"id": "3-provider-a", "loaded": true,
     "has": ["getStreams"], "categories": ["movie", "series"]},
    {"id": "4-provider-b", "loaded": true,
     "has": ["getStreams", "getCatalog", "getMeta"], "categories": ["movie"]},
    {"id": "9-broken", "loaded": false, "has": [], "categories": ["movie"],
     "error": "exports no usable getStreams"}
  ]
}
```

- `ok` is `true` when at least one bundle loaded. It is **not** a startup
  gate: an empty registry is a legal state. The manifest list is pushed by the
  API (`POST /registry/sync`), so a sidecar that has just started with nothing
  pushed yet — or with no committed generation on its volume — answers
  `ok: false` and stays up, waiting. Treating `ok: false` as "the boot failed"
  and exiting would make the service unable to receive the push that fills it.
- `source` is `"panel"`. `generation` is the committed snapshot's number, or
  `null` when the registry is empty. `syncing` is true while a `/registry/sync`
  is running; a second sync during that window shares its answer rather than
  starting another.
- `has` lists the hooks the bundle **actually exports** (`getStreams`,
  `getCatalog`, `getMeta`), not what the manifest claims. `getStreams` is the
  only hook required for a bundle to be `loaded`.
- `error` is present only when `loaded` is `false`, and is the loader's message.
- `id` is the **namespaced key** `<manifest_id>-<provider_id>`, which is what
  `/streams`'s `providers` filter and `order` take.

## `GET /providers` → 200

Same entries as `/healthz`, minus `error`, plus `loaded`:

```json
{"source": "panel", "generation": 3, "lastSyncAt": "2026-10-28T04:50:26.255Z",
 "providers": [{"id": "4-provider-b", "manifestId": "4", "name": "Provider B",
  "categories": ["movie"], "has": ["getStreams","getCatalog","getMeta"],
  "loaded": true}]}
```

This is the provider **catalogue** — what exists — not a health report. Use
`/healthz` to decide whether the service is up.

`boot_id` names the running process and is also in the `/registry/sync` answer. A
restarted sidecar serves its snapshot without the host allow-list, so the API sends
the list to `POST /registry/allow-hosts` when the id changes, or the whole registry
when `generation` is `null`. The list is not kept on disk because bundles can write
there.

## `GET /registry` → 200

The same view as `/providers`, plus the `failed[]` list
(`{id, manifestId, error}`) and `last_sync_at` under this route's spelling. It
exists so the API can report a registry's provenance without parsing `/healthz`.

---

## `POST /registry/sync` → 200

Builds a whole new registry beside the live one and swaps a pointer, so a
request in flight keeps the module objects it started with.

```json
{
  "source": "panel",
  "allow_hosts": ["192.168.1.10"],
  "manifests": [
    {"id": "4",
     "base_url": "https://addon.example/manifest/",
     "enabled": true,
     "providers": [
       {"id": "provider-a", "name": "Provider A",
        "categories": ["movie"], "formats": ["hls"],
        "filename": "providers/provider-a.js",
        "expected_sha256": "e9ab…"}
     ]}
  ]
}
```

Answer:

```json
{"swap": "ok", "generation": 4,
 "loaded": [{"id": "4-provider-a", "manifest_id": "4", "provider_id": "provider-a",
             "name": "Provider A", "hooks": ["getStreams"], "categories": ["movie"],
             "formats": ["hls"], "sha256": "e9ab…"}],
 "failed": [{"id": "9-broken", "manifest_id": "9", "provider_id": "broken",
             "name": "broken", "error": "download failed"}]}
```

- `swap` is `"ok"` when the new registry became live and `"kept"` when the
  previous one stayed. A build replaces the live registry only if something
  usable loaded — **except** that a request asking for nothing (an empty
  `manifests`, or every manifest `enabled: false`) swaps to an empty registry
  on purpose: that is the operator emptying the pool, not a broken build, and
  answering `kept` would leave the old providers serving indefinitely.
- `source`, when supplied, must be `"panel"`; `manifests` must be an array.
- `failed[].error` is one of exactly five strings, so a URL, a query string or
  a hash-mismatch detail never reaches the panel: `bundle hash changed`,
  `download failed`, `invalid bundle filename`, `no usable getStreams`,
  `did not load`.
- A bundle whose bytes do not match its `expected_sha256` is **not written and
  not loaded**.
- `allow_hosts` are exact hostnames the API has authorised from
  `MANIFEST_HOST_ALLOWLIST`. A host named here may be fetched over http and may
  resolve to a private address — that is what makes the operator's own LAN
  addon reachable — and it applies only for the duration of one download.

---

## `POST /registry/allow-hosts` → 200

```json
{"allow_hosts": ["192.168.1.10"]}
```

Replaces the allow-list and touches nothing else. Answers `{"boot_id": "…"}`.

---

## `POST /catalog` → 200

```json
{"provider": "4-provider-a", "type": "movie", "search": "matrix", "page": 1}
```

| Field | Required | Notes |
| --- | --- | --- |
| `provider` | yes | A provider id from `/providers`. |
| `type` | no | `movie` \| `series` \| `anime`. Default `movie`. Any other value → `400`. |
| `search` | no | Free text. Empty/absent means the provider's own default listing (the bundles ignore the query entirely when empty). |
| `page` | no | Integer ≥ 1. Default 1. Translated to `extra.skip = (page-1)*20`, the only pagination vocabulary the bundles speak. |

Response:

```json
{"metas": [{"id": "provider-a:movie:sample-2026", "type": "movie",
  "name": "Sample Title", "poster": "https://cdn.example/poster.jpg",
  "background": "https://cdn.example/bg.jpg",
  "genres": ["Action"], "description": "…"}]}
```

- `metas` is the bundle's own output, sanitised for JSON (functions and
  `undefined` dropped, non-finite numbers nulled, cycles and depth > 12 cut,
  `BigInt` stringified). Its fields beyond `id` are **not** a contract — the Go
  side must only rely on `id`, `type` and `name` being present, and should treat
  everything else as optional decoration.
- **These are provider-native ids** (`<provider>:<kind>:<slug>`), not TMDB ids.
  They are only meaningful to the same provider's `getStreams`.
- A bundle answering a bare array instead of `{metas}` is accepted.

Status codes: `404 provider_unavailable` when the provider is unknown, failed
to load, or has no `getCatalog`; `504 timeout`; `502 provider_error`.

## `POST /live/streams` → 200

The playable streams of **one live-TV channel from one named provider**. It exists
because `/streams` cannot carry a channel: its `id` must be a numeric TMDB id and it
fans out over a category pool, while a channel's id is the bundle's own
(`tv:channel-1`) and only the bundle that listed it can resolve it.

```json
{"provider": "5-live-tv", "id": "tv:channel-1"}
```

| Field | Required | Notes |
| --- | --- | --- |
| `provider` | yes | The **namespaced** key (`<manifest_id>-<provider_id>`), the same spelling `/catalog` takes. |
| `id` | yes | The bundle's own channel id, verbatim. 1–200 characters; not validated further, because it is the bundle's vocabulary. |

The bundle is called as `getStreams(id, "tv")`. Response, with the same candidate
shape and the same normalisation as `/streams` (https only, header allow-list):

```json
{"streams": [{"provider": "5-live-tv", "provider_name": "Live TV Addon",
  "url": "https://cdn.example/index.m3u8", "headers": {}, "quality": "1080p", "format": "hls", "lang": ""}]}
```

- No pool, no fan-out, no cache and no `failed[]`: one provider either answered or
  it did not. An empty `streams` is a channel with no usable signal.
- `404 provider_unavailable` when the provider is unknown, failed to load, is the
  HTTP stream adapter, or has no `getStreams`; `504 timeout`; `502 provider_error`
  (`detail` is the fixed string `"provider failed"`) — including a bundle that
  resolved with something other than an array.
- `400 bad_request` for a blank or over-long `id`.
- Like every route here it is reachable only over the compose network. What keeps
  it from being "run any bundle on any id" is its single client: the Go API sends
  only the provider and id it read out of a signed addon card token.

## `POST /streams` → 200

The fan-out. Request:

```json
{"id": "603", "type": "movie", "season": 1, "episode": 2,
 "providers": ["4-provider-a", "4-provider-b"]}
```

| Field | Required | Notes |
| --- | --- | --- |
| `id` | yes | **The numeric TMDB id as a string.** Not the project's `tmdb:movie:603` form — the Go side splits that and sends the number. A non-numeric id is `400`. |
| `type` | yes | `movie` \| `series` \| `anime`. Selects the provider pool **and** the bundle's media type: `movie`→`movie`, `series`/`anime`→`tv`. |
| `season`, `episode` | no | Absent for films. An `episode` (1 or more) requires a `season` (0 or more; 0 is the specials). A candidate whose file name or label names another episode is dropped; for anime, a running number such as S01E27 is kept. |
| `providers` | no | Allow-list of provider ids. Absent = every provider in the pool. Ids outside the pool are reported in `failed`, not rejected. **These are the namespaced `<manifest_id>-<provider_id>` keys** — the same strings `/healthz` reports as `id`. A plain id from the same pool matches nothing and is reported `"provider unavailable for this media type"`, which reads as "this title has no sources". |
| `order` | no | Namespaced provider ids to try FIRST, in the order given. This is an **ordering, not an exclusion**: a provider it does not name is still asked, after the named ones. Ids not in the pool (another media type, or unknown) are skipped silently rather than reported — the caller ranks the whole registry on every request, so that is the normal case. |
| `cap` | no | Positive integer: after reordering, answer from at most this many providers. `0` or absent means no cap. Applied **after** `order`, so a cap cannot drop the provider the caller asked for first. |
| `imdb` | no | `tt…` id for the addon adapter. Present so HTTP stream addons can be addressed when an IMDb id is supplied; a request without it simply does not ask any addon. |

Response 200 (a fan-out with nothing found is still 200):

```json
{
  "streams": [
    {"provider": "4-provider-a", "provider_name": "Provider A",
     "url": "https://cdn.example/hls/master.m3u8",
     "headers": {"User-Agent": "…", "Referer": "https://addon.example/"},
     "quality": "1080p", "format": "hls", "lang": ""}
  ],
  "partial": true,
  "failed": [{"provider": "4-provider-b", "error": "timeout"}]
}
```

### `StreamCandidate` field list

| Field | Type | Contract |
| --- | --- | --- |
| `provider` | string | The namespaced pool key (`<manifest_id>-<provider_id>`) that produced it. |
| `provider_name` | string | The manifest's human name for that provider (`"Provider A"`). Always a string; `""` when the manifest gave none, and the render site falls back to `provider`. **Not** a second id: `provider` is the working key that `SourceID`, the cache and `provider_stats` key on, and rewriting it from a label would change every id the first time a manifest renamed a provider. |
| `url` | string | **https only.** Fragment stripped; query preserved (a provider URL can carry an `md5=` signature in the query). |
| `headers` | object | Request headers the upstream CDN requires, filtered to `User-Agent`, `Referer`, `Origin`, `Cookie`, `Accept`, `Accept-Language`. Values containing CR/LF are dropped. |
| `quality` | string | e.g. `1080p`, `720p`; `""` when the bundle says nothing. A bare number is normalised to `<n>p`. |
| `format` | string | `hls` or `mp4`. Derived from `isHls`, then a declared format, then the URL (`m3u8` before `mp4`). |
| `lang` | string | e.g. `tr`, `en`; `""` when unknown. |

### What the Go side must never forward to a browser

- **`url`** — never. It is a provider's live, signed media URL. The browser gets
  an opaque `source_id` and a URL on *our* origin. This is the existing scrub
  rule, kept.
- **`headers`** — never as a set the browser controls or sees. `Cookie` and
  `Referer` are credentials for the upstream host; they are replayed by the Go
  proxy on its own outbound request and to the provider's hosts only.

Also never log a full `url`: log scheme+host+path only. The query can contain a
per-session token.

### Fan-out semantics

- Concurrency is capped (`FANOUT_CONCURRENCY`, default 4). Measured: firing all
  eleven movie providers at once took 85.7 s for the pool to drain; four at a
  time drained in 22–28 s.
- Per-provider deadline `PROVIDER_TIMEOUT_SECONDS` (default **20**). Eight
  seconds produced zero candidates from the movie pool on the measured host.
- Total budget `PROVIDER_TOTAL_BUDGET_SECONDS` (default 25). The answer is sent
  when the budget expires, with whatever arrived.
- Early stop once `EARLY_STOP_RESULTS` (default 8) distinct usable candidates
  exist.
- Providers that never answered are listed in `failed` with
  `"cut off: enough results"` (early stop) or `"cut off: budget"` (time budget).
  Those two strings are the caller's signal that nothing is wrong with the
  provider — it simply was not waited for. `"timeout"` means it got its full
  deadline and still did not answer.
- Every `failed[].error` value is one of exactly six constants:
  `"timeout"`, `"cut off: enough results"`, `"cut off: budget"`,
  `"provider failed"`, `"returned no stream list"`,
  `"provider unavailable for this media type"`. `"provider failed"` means the
  bundle threw; `"returned no stream list"` means it resolved with something
  other than an array (a broken bundle, as opposed to one with no source); and
  the last one means the named provider is not in this pool. A bundle's own error
  text is **never** on the wire: it routinely embeds the provider URL it was
  scraping, query token included, and that string would travel into the Go
  server's logs. The full text is logged by this service instead, so diagnose a
  broken bundle from its container log.
- `partial` is true whenever `failed` is non-empty. It is **not** an error: a
  fan-out with zero streams and zero failures means every provider searched and
  none had the title.
- Duplicate URLs are collapsed, keeping the first in pool order.
- A provider that throws, times out, or returns a non-array contributes exactly
  one `failed` entry and never fails the request.

---

## `POST /streams/stream` → 200 NDJSON

The progressive variant of `/streams`. Same request body and same pool, but the
answer is one JSON object per line, **flushed as each provider settles**, so a
viewer sees the first row in seconds instead of at the end of the budget.

```json
{"id": "603", "type": "movie", "order": ["4-provider-a", "4-provider-b"], "cap": 40}
```

The fields are identical to `/streams`'s — `id`, `type`, `season`, `episode`,
`order`, `cap`, `imdb` — and so are their rules. A validation failure is answered
as **normal JSON with a real status code, before any bytes are written**; never
"200, then close", which a client cannot distinguish from an empty pool.

Response head: `200`, `Content-Type: application/x-ndjson; charset=utf-8`,
`Cache-Control: no-store`, `X-Accel-Buffering: no`, no `Content-Length`.

### Event vocabulary

Every line is one object with a `t`. Unknown `t` values are ignored by the Go
client on purpose, so a newer sidecar cannot break an older server.

| `t` | Fields | Meaning |
| --- | --- | --- |
| `ready` | `request_id`, `providers:[{key,display}]`, `total`, `budget_ms`, `cached` | **Always the first line.** The pool about to be scanned; the UI builds its "searching" rows from it. `cached` is always `false` — this process has no per-title cache, and the relay overrides the field with its own answer. |
| `started` | `provider`, `at_ms` | That provider's query has begun. |
| `source` | `provider`, `at_ms`, `provider_name`, `quality`, `format`, `lang`, `headers`, `url` | One usable candidate, ready to play. |
| `empty` | `provider`, `at_ms` | The provider finished and produced nothing. The row **is removed**; it does not become an error. |
| `failed` | `provider`, `error`, `at_ms` | The row is removed. `error` is one of exactly four strings on this route: `"timeout"`, `"provider failed"`, `"returned no stream list"`, or `"cut off: budget"` (see below). |
| `skipped` | `provider`, `reason` | The provider was never asked. `reason` is `budget` today. |
| `hb` | — | Heartbeat every 15 s, so an idle proxy does not close a connection that is merely waiting on a slow site. Not an event about a provider. |
| `done` | `count`, `providers_with_sources`, `partial`, `cut_off`, `cached`, `elapsed_ms` | **Always the terminal line.** The response head is already committed by the time the fan-out runs, so a fan-out that throws reports the failure as `cut_off: "error"` in this event rather than as a 500 nobody can receive. `cut_off` is `"budget"`, `"error"`, or `null` when the pool drained. `cached` is always `false`, for the same reason as `ready.cached`. |

`at_ms` and `elapsed_ms` are measured from the moment the pool was decided, not
from the start of the HTTP exchange: a viewer reading "12 s" wants the scan's
duration.

**`source` carries `url` and `headers`, and that is not a leak here.** This
route's only client is the Go server, which converts the candidate into a
`Source` (no URL, no header values by construction) and proxies the bytes itself.
Nothing on this line reaches a browser. Do not "clean it up" by removing the
fields: the Go side cannot build a playable candidate without them. The
browser-facing shape is the Go relay's, and it is listed under
[`POST /streams`](#what-the-go-side-must-never-forward-to-a-browser).

### How this differs from `/streams`

Three differences, each deliberate (`src/fanout-stream.js`):

- **No early stop.** `EARLY_STOP_RESULTS` is not applied. This path promises the
  viewer that the other providers are still being asked, for up to 120 s, and
  stopping at eight would make that promise false while also caching an incomplete
  list. The cost is more provider load per title, bounded by the concurrency cap.
- **Order of arrival is the contract.** The client appends rows as they land and
  never re-sorts; re-sorting on each event would move rows out from under the
  reader's cursor. Only candidates within one provider's own batch keep their
  order.
- **A client that leaves stops the start of new work, not the work in flight.**
  The providers already running continue to their own deadline, because the
  bundles take no `AbortSignal` and there is nothing to cancel through. That is a
  known, accepted cost. The Go relay, in turn, does not end the fan-out when a tab
  closes: it runs detached for the full budget and writes the answer to the cache,
  so the next viewer of that title pays nothing.

### Counting rules

Deduplication is **per provider** (`normaliseStreams`): a single provider never emits the same URL twice, while two distinct providers returning the same URL each emit their own `source` line with their own display name and headers (e.g. different `Referer`/`Origin` requirements). A provider emits `empty` only when it genuinely returned zero usable candidates.

A provider in flight when the budget expires is reported `failed` with
`cut off: budget`, not with its own error — "we stopped waiting" and "this site
did not answer" call for different reactions. Providers never claimed after the
stop are reported `skipped` with `reason: "budget"`, so the client's provider map
has an answer for every key it drew a row for. The `skipped` line and the failed
entry beside it are one fact told twice, on purpose: the event is for the client's
row map, the failure is for the Go cache, which derives `partial` and
`missing_providers` from it.

A client that disconnects (or whose Go relay hung up) starts no new providers and
emits no further events. The providers it never claimed are still counted as
`cut off: budget` in the fan-out's return value — that value is what a caller
reads when the socket is gone — but no line is written for them, because there is
nobody left to write to.

---

## Environment

| Variable | Default | Meaning |
| --- | --- | --- |
| `PROVIDER_PORT` | `8090` | Listen port. |
| `FANOUT_CONCURRENCY` | `4` | Providers `/streams` asks at once. |
| `STREAM_FANOUT_CONCURRENCY` | `10` | Providers `/streams/stream` asks at once. |
| `PROVIDER_STREAM_BUDGET_SECONDS` | `120` | Whole-stream budget for `/streams/stream`. Hard: the stream always ends with `done`. |
| `PROVIDER_STREAM_PER_PROVIDER_SECONDS` | `30` | Per-provider deadline on `/streams/stream` (defaults to `max(PROVIDER_TIMEOUT_SECONDS, 30)`). |
| `PROVIDER_TIMEOUT_SECONDS` | `20` | Per-provider deadline on `/streams`. |
| `PROVIDER_TOTAL_BUDGET_SECONDS` | `25` | Whole-request budget. |
| `EARLY_STOP_RESULTS` | `8` | Distinct candidates that end the fan-out. |
| `FANOUT_CONCURRENCY` | `4` | Providers in flight at once. |
| `TMDB_API_KEY` | — | Written into `config.json` at startup; some bundles use it to resolve a TMDB id. Never logged, never in the image. |
| `PROVIDERS_CONFIG_OVERRIDE` | — | Path to a config file to use instead of the generated `config.json`. Operator escape hatch for debugging a provider; the file is not written by the process. It has to be inside the sidecar's own directory: the Permission Model lets the process read nothing else. |

## Provider bundles

At boot, the sidecar restores the last committed panel snapshot if one exists:

- `sidecar/registry/state.json` names a generation directory (`gen-<n>/`) that
  a previous `POST /registry/sync` built. It is restored so a restart does not
  have to wait for the API's push.

If no usable snapshot exists the service starts with an empty panel registry and
answers `ok: false` until a sync arrives. It does **not** exit; see `/healthz`
above.

Bundles are **`.cjs`**, and the extension is load-bearing: this package is
`"type": "module"`, so a `.js` bundle would be loaded as ESM and its CommonJS
`module.exports` would be discarded. A panel sync therefore writes every
download as `<sha256[:8]>-<sanitised-id>.cjs` — the content hash is part of
the filename because Node's `require` cache is keyed by absolute path, so new
bytes at the same path would return the old module object and the update would
silently do nothing.

At startup the sidecar writes `sidecar/config.json` (`{"api_keys":{"tmdb":"…"}}`)
so extension bundles read the operator's local config instead of falling back to
remote config fetches or default keys. Every generation directory gets a copy of
it **before** the first bundle in it is required, for the same reason: a bundle
reads the config at module-evaluation time.

## The second adapter: a standard Stremio stream addon

A manifest may also supply candidates over HTTP instead of through a bundle:

```
GET {base_url}/stream/{type}/{id}.json  ->  {"streams":[{"url":…,"name":…,"behaviorHints":{…}}]}
```

`type` is `movie` or `series`; a series id is `tt123:season:episode`. A manifest
joins this pool as one provider keyed `<manifest_id>-stream`, with no row in
`providers[]` (there is no file to download), and only when the manifest's own
`resources[]` declares `stream`. That flag is what stops a manifest without the
route from costing a guaranteed-404 request per title.

Three rules, each of which was a decision rather than an accident:

- **`infoHash` (torrent) and `ytId` (YouTube) candidates are `empty`, never
  `failed`.** The addon worked and answered; we chose not to use a reference we
  cannot proxy. A `failed` entry would make a healthy addon look broken on the
  operator's panel. The check runs before the url-missing rule, so a torrent that
  also carries a `url` is still refused rather than offered as a stream.
- **A dead `/stream` route is `empty` too, and is not retried.** 404, 410 and 403
  mean "this manifest does not serve this route" (for example, a manifest that
  declares `resources:["stream"]` while serving only extension bundles and
  answering 404/403 HTML on `/stream/...`). Such an answer pauses the adapter for
  ten minutes, or until the next `/registry/sync`. An addon that has answered since
  the last sync is not paused: its 404 is about one title.
- **No imdb id means the addon is not asked at all.** Go builds every request from
  a TMDB id, so today that is every request from the API; the `imdb` body field
  exists so this path can be proven from this service's own body. The log says so
  once per provider, and the provider is not reported in `failed` — the wire's
  six constants have no truthful value for "nothing to ask with".

The request is bounded like a bundle download: every redirect hop re-checked by
the policy, the exchange inside the socket exemption for the allow-listed host,
a 1 MiB body cap and a 15 s `AbortSignal` (a race alone does not close the
socket). A quality is extracted from the addon's free-text `name`/`title` rather
than passed through, because the Go ranking reads the LEADING number and
`"Turkish Subtitled | 1080p"` would rank below every measured quality.
`sidecar/adapters-check.mjs` pins all of it.

## Security boundary

`globalThis.fetch` is replaced before any bundle loads (`src/fetch-guard.js`).
A bundle may only fetch http(s) URLs on public addresses: loopback, RFC1918,
link-local (including `169.254.169.254`), CGNAT, multicast, reserved ranges and
internal hostnames are refused, and a hostname that *resolves* to a non-public
address is refused too. This is the same policy as `config.ValidateMediaURL` on
the Go side; the sidecar enforces it because it is the process that opens the
sockets.

A bundle runs in this process, so anything that opens a socket somewhere else would
bypass that. The process therefore runs under Node's Permission Model (the flags are
in `Dockerfile` and in `npm start`): no child processes, worker threads, native
add-ons, WASI or inspector, reads limited to the sidecar's directory, writes limited
to `registry/` and `config.json`. `src/isolation.js` refuses to start the server
without it, and keeps bundles from importing the sidecar's own modules. The model has
no network scope: UDP (`dgram`) is not covered, which is what an egress rule on the
container is for. `guard-check.mjs` runs a hostile bundle against all of this.

**One exemption, and its shape matters.** A manifest host named in the API's
`MANIFEST_HOST_ALLOWLIST` and passed in `allow_hosts` on `/registry/sync` is
exempt *while its bundle is being downloaded* — the operator's own LAN Stremio
addon is the case the allow-list exists for. The exemption travels in an
`AsyncLocalStorage` scope, so it cannot outlive one download and cannot be
acquired by importing a module; a bundle that scrapes a LAN address has earned
an exemption for fetching its own bundle, not for making this sidecar probe the
operator's network. `guard-check.mjs` proves both halves (the exemption works,
and nothing outside its scope is widened with it).

**A panel-managed manifest URL is a field that makes this process execute remote
code.** That is the accepted cost of the feature, and the mitigations are: the
fetch guard on every download, the 2 MiB per-bundle and 128-bundle caps, the
`expected_sha256` pin that refuses a bundle whose bytes changed, and the fact
that a failed build never replaces a live registry.

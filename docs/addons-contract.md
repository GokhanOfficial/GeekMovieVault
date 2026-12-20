# Addons & Sidecar Contract

GeekMovieVault resolves playable streams, addon catalogues, and subtitles through operator-configured manifests managed in `/admin/manifests`.

> For the low-level HTTP JSON contract between the Go API and the Node.js sidecar, see [sidecar/CONTRACT.md](../sidecar/CONTRACT.md).

## Supported Manifest Shapes

The manifest parser (`backend-go/internal/manifests`) accepts two shapes (or a combined manifest carrying both):

1. **Standard Stremio Addon (`resources[]` + `catalogs[]`)**:
   - Catalogues are fetched by Go over HTTP (`GET {base}/catalog/{type}/{id}.json`).
   - Subtitles are fetched by Go (`GET {base}/subtitles/{type}/{id}.json`).
   - HTTP `stream` resources are queried by the sidecar (`GET {base}/stream/{type}/{id}.json`) when the resource declares standard media ID prefixes (`tt`, `tmdb:`, `kitsu:`) or omits `idPrefixes`.
2. **JavaScript Extension Manifest (`scrapers[]`)**:
   - Declares CommonJS provider bundles (`getStreams`, optional `getCatalog` and `getMeta`).
   - Downloaded by the sidecar into isolated generation directories (`/app/registry/gen-<n>/`) and executed inside the `provider` container.

## Integrity & Approval Flow

1. When an admin adds a manifest URL, Go fetches and parses the manifest metadata.
2. Go pushes the enabled manifest list to the sidecar (`POST /registry/sync`).
3. On first download, each bundle's SHA-256 digest is recorded in SQLite.
4. On subsequent syncs, Go sends the recorded `expected_sha256`. If the upstream file's hash changes, the sidecar **refuses to load** that bundle and reports `bundle hash changed` until an admin explicitly reviews and approves the new digest in `/admin/manifests` (or enables auto-approve per manifest).

## LAN Addons

By default, both Go and the sidecar refuse non-HTTPS URLs and private/loopback IP ranges. If you run your own Stremio addon on your local network (for example, `http://192.168.1.10:11470/manifest.json`), add its exact hostname or IP to `MANIFEST_HOST_ALLOWLIST` in `.env`:

```env
MANIFEST_HOST_ALLOWLIST=192.168.1.10
```

`MANIFEST_HOST_ALLOWLIST` applies only to manifest/addon fetches and never relaxes SSRF protection on resolved media stream URLs.

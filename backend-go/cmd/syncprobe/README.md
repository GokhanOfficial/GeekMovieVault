# syncprobe

Run manually from `backend-go` on a development machine. Supply both client IDs
through the environment (use secret injection to avoid shell history).

```sh
SIMKL_CLIENT_ID=... TRAKT_CLIENT_ID=... go run ./cmd/syncprobe -out internal/integrations/testdata/mapping/live
go test -count=1 -v ./internal/integrations -run '^TestMappingFixtures$'
```

Use `-only` with `the-expanse`, `one-piece`, `attack-on-titan`, `frieren`,
`game-of-thrones` (TMDB 1399, S00E01 special), or `the-matrix`.
A failed lookup returns a nonzero exit code and leaves prior captures in place.
Review the diff before accepting new anchors.

Only public catalogue GETs are sent, spaced 500 ms apart. No OAuth, user
endpoints, redirects or request logging. SIMKL receives its client ID in
the query, Trakt in a header. Fixtures retain numeric catalogue fields only.
CI replays local files and skips missing samples.

[SIMKL search](https://api.simkl.org/api-reference/simkl/search-by-id)
uses TMDB plus type. For Attack on Titan, MAL 40028 and 48583 distinguish
the two cours around S04E16/17. Each detail must link back to TMDB 1429.
[Public anime episodes](https://api.simkl.org/api-reference/simkl/get-anime-episodes)
document TVDB numbering. Only [sync](https://api.simkl.org/api-reference/simkl/get-all-items)
documents `full_seasons_tmdb`. Synthetic examples include those blocks.
A missing live block tests safe rejection and cannot confirm the sync mapping.
[Trakt seasons](https://github.com/trakt/trakt-api/blob/master/projects/api/src/contracts/shows/index.ts)
use `extended=full` to check absolute numbering when present. Tests wrap
the observed fields in simulated watched responses, one episode at a time.

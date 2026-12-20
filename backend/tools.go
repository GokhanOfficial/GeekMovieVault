//go:build tools

// Package tools sabit bağımlılıkları (tools.go deseni) tutar.
//
// Bu dosya derlenmez (tools build tag'i) ve binary'ye girmez. Amacı `go mod tidy`
// komutunun henüz hiç kullanılmayan `golang.org/x/sync` ve `golang.org/x/time`
// paketlerini go.mod'dan düşürmesini engellemektir.
//
// Kullanım yerleri:
//   - golang.org/x/sync/errgroup, golang.org/x/sync/singleflight
//     internal/catalog/{tmdb,cache}.go, internal/handler/media.go
//   - golang.org/x/time/rate
//     internal/middleware/ratelimit.go
package tools

import (
	_ "golang.org/x/sync/errgroup"
	_ "golang.org/x/sync/singleflight"
	_ "golang.org/x/time/rate"
)

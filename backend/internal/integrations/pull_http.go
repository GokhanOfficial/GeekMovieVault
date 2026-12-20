package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errMaxItems = errors.New("SIMKL max_items")

func responseLimit(path string) int64 {
	if strings.HasPrefix(path, "/sync/all-items/") || strings.HasPrefix(path, "/sync/watched/") || strings.HasPrefix(path, "/sync/watchlist") {
		return 64 << 20
	}
	return maxExternalBodyBytes
}

func rateLimitError(h http.Header) error {
	value := strings.TrimSpace(h.Get("Retry-After"))
	seconds, err := strconv.Atoi(value)
	if err != nil {
		until, err := http.ParseTime(value)
		if err != nil {
			return errors.New("rate limited (HTTP 429)")
		}
		seconds = int(math.Ceil(time.Until(until).Seconds()))
	}
	return fmt.Errorf("rate limited, retry after %ds", max(0, seconds))
}

func (s *Service) fetch(ctx context.Context, cfg IntegrationConfig, path string, out any) (http.Header, error) {
	return s.readPull(ctx, cfg, path, func(d *json.Decoder) error { return d.Decode(out) })
}

// Keep the response limit even when decoding incrementally. A second decode
// checks for both trailing data and truncation at the limit.
func (s *Service) readPull(ctx context.Context, cfg IntegrationConfig, path string, decode func(*json.Decoder) error) (http.Header, error) {
	open := s.Simkl.openJSON
	if cfg.Provider == ProviderTrakt {
		open = s.Trakt.openJSON
	}
	resp, err := open(ctx, http.MethodGet, path, cfg, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, fmt.Errorf("%w: %s %s", ErrUnauthorized, cfg.Provider, path)
	case http.StatusTooManyRequests:
		return nil, rateLimitError(resp.Header)
	default:
		if resp.StatusCode == 400 && cfg.Provider == ProviderSimkl {
			var e struct{ Error string }
			if json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&e) == nil && e.Error == "max_items" {
				return nil, errMaxItems
			}
		}
		return nil, fmt.Errorf("%s %s HTTP %d", cfg.Provider, path, resp.StatusCode)
	}
	reader := &io.LimitedReader{R: resp.Body, N: responseLimit(path) + 1}
	decoder := json.NewDecoder(reader)
	err = decode(decoder)
	if err == nil {
		if _, extra := decoder.Token(); extra != io.EOF {
			err = errors.New("unexpected trailing data")
		}
	}
	if reader.N <= 0 {
		return nil, fmt.Errorf("%s exceeds response limit", path)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return resp.Header, nil
}

func expectToken(d *json.Decoder, want json.Delim) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	if token != want {
		return fmt.Errorf("expected %c", want)
	}
	return nil
}

// Decode one title at a time. A type mismatch in a complete object can be
// isolated, whereas malformed JSON invalidates the page.
func readEntries(d *json.Decoder, visit func(pullEntry)) error {
	if err := expectToken(d, '['); err != nil {
		return err
	}
	for d.More() {
		var entry pullEntry
		if err := d.Decode(&entry); err != nil {
			var mismatch *json.UnmarshalTypeError
			if !errors.As(err, &mismatch) {
				return err
			}
			entry = pullEntry{}
		}
		visit(entry)
	}
	return expectToken(d, ']')
}

package handler

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/errgroup"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/models"
)

// This budget covers the display pass, including the SQLite reads.
// Detail can fan out to seasons, so also cap how many misses one page starts.
const (
	savedBudget      = 300 * time.Millisecond
	savedLookups     = 16
	savedConcurrency = 4

	// favoritesBudget bounds the lookups for favourites that have no name in any
	// language yet.
	favoritesBudget = 5 * time.Second
)

type savedKey struct{ id, kind string }

// A next-episode check may already have fetched the detail, or tried and
// failed. A present key with a zero item skips a second upstream attempt.
type progressLookups map[string]catalog.MediaItem

type savedOptions struct {
	favorites bool
	progress  progressLookups
}

// savedMedia decorates response copies only. Favourites have no stored title
// of their own, so keep an older language as a last resort for those rows, and
// give one known in no language at all the whole favourites budget: without the
// lookup it would be reported as unavailable.
func (h *Handler) savedMedia(ctx context.Context, keys []savedKey, opts savedOptions) (map[savedKey]catalog.MediaItem, int) {
	full, cancelFull := context.WithTimeout(ctx, favoritesBudget)
	defer cancelFull()
	ctx, cancel := context.WithTimeout(ctx, savedBudget)
	defer cancel()
	missing := make(map[savedKey]bool)
	ids := make([]string, 0, len(keys))
	for _, key := range keys {
		if !missing[key] {
			ids = append(ids, key.id)
			missing[key] = true
		}
	}
	readCtx := ctx
	if opts.favorites {
		readCtx = full
	}
	items := h.readSavedCache(readCtx, ids, missing, opts.favorites)
	type lookup struct {
		key     savedKey
		id      catalog.ID
		ctx     context.Context
		started bool
		item    catalog.MediaItem
	}
	var pending, unnamed []lookup
	var fresh []catalog.MediaItem
	for _, key := range keys {
		if !missing[key] {
			continue
		}
		delete(missing, key)
		if item, attempted := opts.progress[key.id]; attempted {
			if item.ID != "" {
				items[key] = item
				fresh = append(fresh, item)
			}
			continue
		}
		id, ok := catalog.ParseID(key.id)
		if h.Catalog == nil || !ok {
			continue
		}
		if _, named := items[key]; opts.favorites && !named {
			unnamed = append(unnamed, lookup{key: key, id: id, ctx: full})
		} else if len(pending) < savedLookups {
			pending = append(pending, lookup{key: key, id: id, ctx: ctx})
		}
	}
	pending = append(unnamed, pending...)
	var g errgroup.Group
	g.SetLimit(savedConcurrency)
	for i := range pending {
		g.Go(func() error {
			job := &pending[i]
			if job.ctx.Err() != nil {
				return nil
			}
			job.started = true
			detail, err := h.Catalog.Detail(job.ctx, job.id)
			if err == nil {
				job.item = displayMetadata(job.id, &detail)
			}
			return nil
		})
	}
	_ = g.Wait()
	calls := 0
	for _, job := range pending {
		if job.started {
			calls++
		}
		if job.item.ID != "" {
			items[job.key] = job.item
			fresh = append(fresh, job.item)
		}
	}
	h.cacheMedia(ctx, fresh...)
	return items, calls
}

func displayMetadata(id catalog.ID, detail *catalog.Detail) catalog.MediaItem {
	if detail == nil {
		return catalog.MediaItem{}
	}
	item := secureArtwork(detail.MediaItem)
	item.ID, item.Type = id.String(), id.Type
	return item
}

// Read bounded batches and leave only misses in missing. A fallback row does
// not suppress a lookup for the requested language.
func (h *Handler) readSavedCache(ctx context.Context, ids []string, missing map[savedKey]bool, favorites bool) map[savedKey]catalog.MediaItem {
	lang := catalog.LanguageOf(ctx)
	items := make(map[savedKey]catalog.MediaItem)
	query := `SELECT media_id, media_type, title, poster, backdrop, year, vote_average, genre_ids, runtime, language
 FROM media_cache WHERE media_id IN (?)`
	if favorites {
		query += " ORDER BY language=? DESC, last_seen_at DESC"
	} else {
		query += " AND language=?"
	}
	for len(ids) > 0 && ctx.Err() == nil && h.DB != nil {
		n := min(len(ids), 500)
		sql, args, err := sqlx.In(query, ids[:n], lang)
		var rows []struct {
			models.CachedMedia
			Language string `db:"language"`
		}
		if err != nil || h.DB.SelectContext(ctx, &rows, sql, args...) != nil {
			break
		}
		for _, row := range rows {
			key := savedKey{row.MediaID, row.MediaType}
			if _, ok := items[key]; ok {
				continue
			}
			items[key] = secureArtwork(cachedMediaToItem(row.CachedMedia))
			if row.Language == lang {
				delete(missing, key)
			}
		}
		ids = ids[n:]
	}
	return items
}

func (h *Handler) localizeProgress(ctx context.Context, rows []integrations.ProgressItem, lookups progressLookups) {
	keys := make([]savedKey, len(rows))
	for i, r := range rows {
		keys[i] = savedKey{r.MediaID, r.MediaType}
	}
	items, _ := h.savedMedia(ctx, keys, savedOptions{progress: lookups})
	for i, key := range keys {
		item := items[key]
		rows[i].Title = firstNonEmptyString(item.Title, rows[i].Title)
		rows[i].Poster = firstNonEmptyString(item.Poster, rows[i].Poster)
		rows[i].Backdrop = firstNonEmptyString(item.Backdrop, rows[i].Backdrop)
	}
}

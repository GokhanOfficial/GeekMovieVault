// Package models defines database entity structs.
package models

import "time"

// User represents a registered user account.
type User struct {
	ID             int       `db:"id"               json:"id"`
	Username       string    `db:"username"          json:"username"`
	PasswordHash   string    `db:"password_hash"     json:"-"`
	DisplayName    *string   `db:"display_name"      json:"display_name"`
	IsAdmin        bool      `db:"is_admin"          json:"is_admin"`
	TelegramChatID *string   `db:"telegram_chat_id"  json:"telegram_chat_id"`
	CreatedAt      time.Time `db:"created_at"        json:"created_at"`
}

// Favorite represents a user's bookmarked media item.
//
// CreatedAt is a string here even though User.CreatedAt is a time.Time. The
// reason is the client contract: the favourites endpoint historically returned
// `created_at` exactly as SQLite stores it ("2006-01-02 15:04:05"), and
// handler/favorites.go relied on that. database/sql happily converts a
// time.Time into a string destination (emitting RFC3339Nano), so keeping the
// string type preserves the previous wire format while leaving User alone.
type Favorite struct {
	ID        int    `db:"id"         json:"id"`
	UserID    int    `db:"user_id"    json:"user_id"`
	MediaID   string `db:"media_id"   json:"media_id"`
	MediaType string `db:"media_type" json:"media_type"`
	CreatedAt string `db:"created_at" json:"created_at"`
}

// PageVisit logs when a user views a media detail page.
type PageVisit struct {
	ID        int    `db:"id"         json:"id"`
	UserID    int    `db:"user_id"    json:"user_id"`
	MediaID   string `db:"media_id"   json:"media_id"`
	MediaType string `db:"media_type" json:"media_type"`
	VisitedAt string `db:"visited_at" json:"visited_at"`
}

// DownloadLog tracks download/stream sessions and their byte counts.
type DownloadLog struct {
	ID               int    `db:"id"                json:"id"`
	UserID           int    `db:"user_id"           json:"user_id"`
	MediaID          string `db:"media_id"          json:"media_id"`
	MediaType        string `db:"media_type"        json:"media_type"`
	BytesTransferred int64  `db:"bytes_transferred" json:"bytes_transferred"`
	StartedAt        string `db:"started_at"        json:"started_at"`
	Completed        bool   `db:"completed"         json:"completed"`
}

// Genre is a row of the genre category dictionary (migration 003).
//
// The table is the single source of truth for categories: the media handlers no
// longer carry a hard-coded genre map, so adding a category is a row insert.
//
// MovieID and TVID are two columns because TMDB numbers movie and TV genres in
// separate id spaces: "action" is 28 for films and 10759 for series, while
// "comedy" is 35 in both. One field would therefore be wrong for one side of
// every filtered browse. TVID is a pointer so "no id in the TV space" is
// representable and distinguishable from a genre whose id happens to be 0 —
// a series browse on a movie-only genre must be rejected, not run with a made-up
// id. There is no probe state: TMDB's genre lists are fixed, so a genre is never
// "possibly unsupported".
type Genre struct {
	Key       string `db:"key"          json:"key"`
	MovieID   int    `db:"movie_id"     json:"movie_id"`
	TVID      *int   `db:"tv_id"        json:"tv_id,omitempty"`
	LabelTR   string `db:"label_tr"     json:"label_tr"`
	Icon      string `db:"icon"         json:"icon"`
	Group     string `db:"group_name"   json:"group"`
	SortOrder int    `db:"sort_order"   json:"sort_order"`
	Enabled   bool   `db:"enabled"      json:"enabled"`
	UpdatedAt string `db:"updated_at"   json:"updated_at"`
}

// CachedMedia is a row of the persistent media metadata cache (migration 004).
// It deliberately holds no video links — only the fields the UI renders.
type CachedMedia struct {
	MediaID     string  `db:"media_id"     json:"media_id"`
	MediaType   string  `db:"media_type"   json:"media_type"`
	Title       string  `db:"title"        json:"title"`
	Poster      string  `db:"poster"       json:"poster"`
	Backdrop    string  `db:"backdrop"     json:"backdrop"`
	Year        string  `db:"year"         json:"year"`
	VoteAverage float64 `db:"vote_average" json:"vote_average"`
	GenreIDs    string  `db:"genre_ids"    json:"genre_ids"`
	Runtime     int     `db:"runtime"      json:"runtime"`
	FirstSeenAt string  `db:"first_seen_at" json:"first_seen_at"`
	LastSeenAt  string  `db:"last_seen_at"  json:"last_seen_at"`
}

package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const defaultMDBListBaseURL = "https://api.mdblist.com"

// MDBListClient talks to the MDBList API using per-user API keys.
type MDBListClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewMDBListClient returns an MDBListClient with bounded timeouts.
func NewMDBListClient() *MDBListClient {
	return &MDBListClient{
		BaseURL:    defaultMDBListBaseURL,
		HTTPClient: &http.Client{Timeout: defaultHTTPTimeout},
	}
}

func (c *MDBListClient) baseURL() string {
	if c != nil && strings.TrimSpace(c.BaseURL) != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultMDBListBaseURL
}

func (c *MDBListClient) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: defaultHTTPTimeout}
}

func (c *MDBListClient) doGET(ctx context.Context, path, apiKey string) (int, []byte, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return 0, nil, fmt.Errorf("%w: MDBList API anahtarı gerekli", ErrNotConfigured)
	}

	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	fullURL := c.baseURL() + path + sep + "apikey=" + url.QueryEscape(apiKey)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("mdblist build request: %s", SanitizeError(err, apiKey))
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		// Always sanitize so ?apikey=... never appears in returned errors.
		return 0, nil, fmt.Errorf("mdblist request failed: %s", SanitizeError(err, apiKey))
	}
	defer resp.Body.Close()
	captureQuota(ctx, resp.Header)
	if resp.StatusCode == http.StatusTooManyRequests {
		return resp.StatusCode, nil, rateLimitError(resp.Header)
	}

	body, err := readBoundedBody(resp.Body, maxExternalBodyBytes)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("mdblist read response: %w", err)
	}
	return resp.StatusCode, body, nil
}

// VerifyUser validates an MDBList API key via GET /user?apikey=...
func (c *MDBListClient) VerifyUser(ctx context.Context, apiKey string) (string, error) {
	status, body, err := c.doGET(ctx, "/user", apiKey)
	if err != nil {
		return "", err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return "", errors.New("MDBList API anahtarı geçersiz")
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("MDBList /user HTTP %d", status)
	}

	var resp struct {
		Username string  `json:"username"`
		UserID   flexInt `json:"user_id"`
		Error    string  `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("mdblist decode /user: %w", err)
	}
	if resp.Error != "" {
		return "", fmt.Errorf("MDBList: %s", SanitizeError(errors.New(resp.Error), apiKey))
	}
	name := strings.TrimSpace(resp.Username)
	if name == "" && int(resp.UserID) > 0 {
		name = strconv.Itoa(int(resp.UserID))
	}
	return name, nil
}

type mdblistRawItem struct {
	ID          flexInt `json:"id"`
	TMDBID      flexInt `json:"tmdb_id"`
	TMDBIDAlt   flexInt `json:"tmdbid"`
	IMDbID      string  `json:"imdb_id"`
	Title       string  `json:"title"`
	Year        flexInt `json:"year"`
	ReleaseYear flexInt `json:"release_year"`
	MediaType   string  `json:"mediatype"`
	Type        string  `json:"type"`
	Poster      string  `json:"poster"`
}

func (r mdblistRawItem) toListItem(defaultType string) (ListItem, bool) {
	tmdbID := int(r.TMDBID)
	if tmdbID <= 0 {
		tmdbID = int(r.TMDBIDAlt)
	}
	if tmdbID <= 0 {
		tmdbID = int(r.ID)
	}
	if tmdbID <= 0 {
		return ListItem{}, false
	}

	rawType := strings.ToLower(strings.TrimSpace(r.MediaType))
	if rawType == "" {
		rawType = strings.ToLower(strings.TrimSpace(r.Type))
	}
	if rawType == "" {
		rawType = defaultType
	}

	var mt string
	switch rawType {
	case "movie", "movies":
		mt = "movie"
	case "show", "shows", "tv", "serie", "series":
		mt = "serie"
	case "anime":
		mt = "anime"
	default:
		mt = "movie"
	}

	mid := CanonicalMediaID(mt, tmdbID)
	if mid == "" {
		return ListItem{}, false
	}

	yearNum := int(r.ReleaseYear)
	if yearNum <= 0 {
		yearNum = int(r.Year)
	}
	year := ""
	if yearNum > 0 {
		year = strconv.Itoa(yearNum)
	}

	return ListItem{
		MediaID:   mid,
		MediaType: mt,
		IMDbID:    strings.TrimSpace(r.IMDbID),
		TMDBID:    tmdbID,
		Title:     strings.TrimSpace(r.Title),
		Poster:    strings.TrimSpace(r.Poster),
		Year:      year,
	}, true
}

func decodeMDBListItems(body []byte) ([]ListItem, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return []ListItem{}, nil
	}

	seen := make(map[string]struct{})
	out := []ListItem{}
	appendItem := func(r mdblistRawItem, defType string) {
		item, ok := r.toListItem(defType)
		if !ok {
			return
		}
		if _, dup := seen[item.MediaID]; dup {
			return
		}
		seen[item.MediaID] = struct{}{}
		out = append(out, item)
	}

	// MDBList endpoints can return either a JSON array [...] or an object { "movies": [...], "shows": [...] }.
	if trimmed[0] == '[' {
		var flat []mdblistRawItem
		if err := json.Unmarshal(trimmed, &flat); err != nil {
			return nil, fmt.Errorf("mdblist decode items array: %w", err)
		}
		for _, r := range flat {
			appendItem(r, "movie")
		}
		return out, nil
	}

	var grouped struct {
		Movies []mdblistRawItem `json:"movies"`
		Shows  []mdblistRawItem `json:"shows"`
	}
	if err := json.Unmarshal(trimmed, &grouped); err != nil {
		return nil, fmt.Errorf("mdblist decode items object: %w", err)
	}
	for _, r := range grouped.Movies {
		appendItem(r, "movie")
	}
	for _, r := range grouped.Shows {
		appendItem(r, "serie")
	}
	return out, nil
}

// GetWatchlist pulls the user's MDBList watchlist via GET /watchlist/items?apikey=...
func (c *MDBListClient) GetWatchlist(ctx context.Context, apiKey string) ([]ListItem, error) {
	status, body, err := c.doGET(ctx, "/watchlist/items", apiKey)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound || status == http.StatusNoContent {
		return []ListItem{}, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, errors.New("MDBList API anahtarı geçersiz")
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("MDBList /watchlist/items HTTP %d", status)
	}
	return decodeMDBListItems(body)
}

// GetUserLists pulls all user collections via GET /lists/user and
// GET /lists/{id}/items.
func (c *MDBListClient) GetUserLists(ctx context.Context, apiKey string) ([]ExternalList, error) {
	status, body, err := c.doGET(ctx, "/lists/user", apiKey)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound || status == http.StatusNoContent {
		return []ExternalList{}, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, errors.New("MDBList API anahtarı geçersiz")
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("MDBList /lists/user HTTP %d", status)
	}

	var rawLists []struct {
		ID   flexInt `json:"id"`
		Name string  `json:"name"`
		Slug string  `json:"slug"`
	}
	if err := json.Unmarshal(body, &rawLists); err != nil {
		return nil, fmt.Errorf("mdblist decode /lists/user: %w", err)
	}
	if len(rawLists) > maxCustomLists {
		rawLists = rawLists[:maxCustomLists]
	}

	out := make([]ExternalList, 0, len(rawLists))
	for _, l := range rawLists {
		if int(l.ID) <= 0 {
			continue
		}
		idStr := strconv.Itoa(int(l.ID))
		itemStatus, itemBody, itemErr := c.doGET(ctx, "/lists/"+idStr+"/items", apiKey)
		if itemStatus == http.StatusTooManyRequests {
			return nil, itemErr
		}
		if itemErr != nil || itemStatus < 200 || itemStatus >= 300 {
			continue
		}
		items, decErr := decodeMDBListItems(itemBody)
		if decErr != nil {
			continue
		}
		slug := strings.TrimSpace(l.Slug)
		if slug == "" {
			slug = Slugify(l.Name)
		}
		out = append(out, ExternalList{
			ExternalID: idStr,
			Slug:       slug,
			Name:       strings.TrimSpace(l.Name),
			Items:      items,
		})
	}
	return out, nil
}

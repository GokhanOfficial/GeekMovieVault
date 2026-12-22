package catalog

// Title handling that has nothing to do with the transport: which script a title
// is written in, how two spellings of one title compare, and the order a search
// page is shown in.

import (
	"context"
	"math"
	"sort"
	"strings"
	"unicode"
)

// LacksLatin reports whether s is written entirely in another script. A title
// without letters ("1917") is readable everywhere and does not count.
func LacksLatin(s string) bool {
	return lacksReadableLetters(s, false)
}

// UnreadableTitle also accepts Cyrillic for Russian viewers.
func UnreadableTitle(ctx context.Context, s string) bool {
	return lacksReadableLetters(s, LanguageOf(ctx) == "ru")
}

func lacksReadableLetters(s string, cyrillic bool) bool {
	letters := false
	for _, r := range s {
		if unicode.Is(unicode.Latin, r) || cyrillic && unicode.Is(unicode.Cyrillic, r) {
			return false
		}
		letters = letters || unicode.IsLetter(r)
	}
	return letters
}

// foldedLetters maps the accented Latin letters onto the letter a viewer types
// when they do not have that key. Turkish dotless ı and dotted i are one letter
// here: "isik" has to find "Işık". A table rather than x/text, which is not a
// dependency of this module.
var foldedLetters = func() map[rune]string {
	m := make(map[rune]string)
	for base, accented := range map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ďđð", "e": "èéêëēĕėęě", "g": "ĝğġģ",
		"h": "ĥħ", "i": "ìíîïĩīĭįı", "j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņň",
		"o": "òóôõöøōŏő", "r": "ŕŗř", "s": "śŝşšș", "t": "ţťŧț", "u": "ùúûüũūŭůűų",
		"w": "ŵ", "y": "ýÿŷ", "z": "źżž", "ss": "ß", "ae": "æ", "oe": "œ", "th": "þ",
	} {
		for _, r := range accented {
			m[r] = base
		}
	}
	return m
}()

// foldTitle reduces a title to the form two spellings of it share: lower case,
// no diacritics, punctuation as single spaces ("Spider-Man" is "spider man") and
// no leading English article ("The Matrix" is "matrix").
func foldTitle(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		r = unicode.ToLower(r)
		switch {
		case r == '\'' || r == '’' || unicode.Is(unicode.Mn, r):
			// Apostrophes and combining marks vanish rather than split a word.
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mc, r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			if base, ok := foldedLetters[r]; ok {
				b.WriteString(base)
			} else {
				b.WriteRune(r)
			}
		default:
			space = true
		}
	}
	out := b.String()
	for _, article := range []string{"the ", "a ", "an "} {
		if rest, ok := strings.CutPrefix(out, article); ok {
			return rest
		}
	}
	return out
}

// Search tiers, best first.
const (
	matchExact = iota
	matchPrefix
	matchContains
	matchOther // TMDB matched on an alternative title this client never sees
)

// searchVoteFloor is the vote count below which a title match says little: every
// famous film has a dozen unrated uploads of the same name.
const searchVoteFloor = 10

func matchTier(query, title string) int {
	title = foldTitle(title)
	switch {
	case title == "":
		return matchOther
	case title == query:
		return matchExact
	case strings.HasPrefix(title, query):
		return matchPrefix
	case strings.Contains(" "+title, " "+query):
		return matchContains
	}
	return matchOther
}

// rankSearch orders one page of search results by how well the title or the
// original title matches, then by how many people know the title.
//
// It only ever REORDERS the page TMDB returned: no row is dropped and none moves
// between pages, so the totals and "next page" keep meaning what TMDB says. The
// cost is that a better match on page 2 stays on page 2.
//
// A row without a poster, and a row (nearly) nobody has voted on, is ranked one
// tier lower for each. Equal rows keep TMDB's order, so the result is the same on
// every request.
func rankSearch(items []MediaItem, query string) {
	q := foldTitle(query)
	if q == "" {
		return
	}
	type ranked struct {
		item   MediaItem
		tier   int
		weight float64
	}
	rows := make([]ranked, len(items))
	for i, it := range items {
		tier := min(matchTier(q, it.Title), matchTier(q, it.OriginalTitle))
		if it.Poster == "" {
			tier++
		}
		if it.VoteCount < searchVoteFloor {
			tier++
		}
		rows[i] = ranked{it, tier, math.Log1p(float64(it.VoteCount)) + math.Log1p(math.Max(it.Popularity, 0))}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if (a.item.Poster == "") != (b.item.Poster == "") {
			return a.item.Poster != ""
		}
		return a.weight > b.weight
	})
	for i, r := range rows {
		items[i] = r.item
	}
}

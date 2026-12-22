package catalog

import "context"

type languageKey struct{}

// The UI and preferences use short IDs. Only the TMDB boundary uses locale tags.
var languageTags = map[string]string{
	"tr": "tr-TR", "en": langEN, "de": "de-DE", "fr": "fr-FR",
	"es": "es-ES", "pt-BR": "pt-BR", "it": "it-IT", "ru": "ru-RU",
}

func ValidLanguage(id string) bool {
	_, ok := languageTags[id]
	return ok
}

func WithLanguage(ctx context.Context, id string) context.Context {
	if !ValidLanguage(id) {
		id = "tr"
	}
	return context.WithValue(ctx, languageKey{}, id)
}

func LanguageOf(ctx context.Context) string {
	if id, ok := ctx.Value(languageKey{}).(string); ok {
		return id
	}
	return "tr"
}

func languageTag(ctx context.Context) string { return languageTags[LanguageOf(ctx)] }

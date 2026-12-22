package integrations

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"geekmovievault/internal/httputil"
)

// Legacy rows store only display strings. Decode at the API boundary, leaving
// the stored sync result and any fields from newer writers intact.
func reasonCode(reason *string) string {
	if reason != nil {
		if strings.HasPrefix(*reason, "SIMKL: izleme geçmişi olan başlık") {
			return httputil.CodeSimklHistoryRemovalBlocked
		}
		switch *reason {
		case "missing TMDB episode mapping":
			return httputil.CodeMissingTmdbEpisodeMapping
		case "invalid episode number":
			return httputil.CodeInvalidEpisodeNumber
		case "missing TMDB id":
			return httputil.CodeMissingTmdbId
		case "invalid media record":
			return httputil.CodeInvalidMediaRecord
		case "push not_found":
			return httputil.CodePushNotFound
		}
	}
	return httputil.CodeUnmatched
}

func withWarningCodes(raw json.RawMessage) json.RawMessage {
	var result map[string]json.RawMessage
	var warnings []string
	if json.Unmarshal(raw, &result) != nil || json.Unmarshal(result["warnings"], &warnings) != nil || len(warnings) == 0 {
		return raw
	}
	codes := make([]string, len(warnings))
	params := make([]map[string]any, len(warnings))
	for i, w := range warnings {
		codes[i], params[i] = warningInfo(w)
	}
	result["warning_codes"], _ = json.Marshal(codes)
	result["warning_params"], _ = json.Marshal(params)
	out, err := json.Marshal(result)
	if err != nil {
		return raw
	}
	return out
}

var removalCodes = map[string]string{
	"page fetch failed":     httputil.CodeRemovalsPageFetchFailed,
	"invalid page count":    httputil.CodeRemovalsInvalidPageCount,
	"incomplete pagination": httputil.CodeRemovalsIncompletePagination,
	"page cap reached":      httputil.CodeRemovalsPageCapReached,
	"ID fetch failed":       httputil.CodeRemovalsIdFetchFailed,
	"invalid SIMKL id":      httputil.CodeRemovalsInvalidSimklId,
}

func warningInfo(message string) (string, map[string]any) {
	if value, ok := strings.CutSuffix(message, " bölüm SIMKL numarasıyla eşlendi"); ok {
		if count, err := strconv.Atoi(value); err == nil {
			return httputil.CodeSimklEpisodeFallback, map[string]any{"count": count}
		}
	}
	if bucket, reason, ok := strings.Cut(message, ": removals skipped ("); ok {
		if code := removalCodes[strings.TrimSuffix(reason, ")")]; code != "" {
			return code, map[string]any{"bucket": bucket}
		}
	}
	return httputil.CodeSyncWarning, nil
}

var httpStatusPattern = regexp.MustCompile(`\bHTTP ([1-5][0-9]{2})\b`)

// ErrorInfo also covers persisted integration errors. Never copy arbitrary
// upstream diagnostics or credentials into translation parameters.
func ErrorInfo(message string) (string, map[string]any) {
	switch {
	case message == "":
		return "", nil
	case message == "redirect_uri must match this host and path /api/auth/callback/trakt", message == "redirect_uri must match this host and path /api/auth/callback/simkl":
		return httputil.CodeRedirectMismatch, map[string]any{"path": strings.TrimPrefix(message, "redirect_uri must match this host and path ")}
	case strings.HasPrefix(message, "request host is required"):
		return httputil.CodeRedirectHostRequired, nil
	case strings.HasPrefix(message, "redirect_uri must be a clean"):
		return httputil.CodeInvalidCallbackUrl, nil
	case strings.Contains(message, "redirect_uri"):
		return httputil.CodeInvalidRedirectUri, nil
	case strings.Contains(message, "Members listesine"):
		return httputil.CodeApplicationMembershipRequired, nil
	case strings.Contains(message, "Client ID ve device_code"):
		return httputil.CodeDeviceCredentialsRequired, nil
	case strings.Contains(message, "Client ID ve Client Secret"):
		return httputil.CodeClientCredentialsRequired, nil
	case strings.Contains(message, "Client ID"):
		return httputil.CodeClientIdRequired, nil
	case strings.Contains(message, "yenileme"):
		return httputil.CodeRefreshCredentialsRequired, nil
	case strings.Contains(message, "boş access_token"):
		return httputil.CodeMissingAccessToken, nil
	case strings.Contains(message, "API anahtarı geçersiz"):
		return httputil.CodeInvalidApiKey, nil
	case strings.Contains(message, "API anahtarı gerekli"):
		return httputil.CodeApiKeyRequired, nil
	case strings.Contains(message, "yapılandırılmamış"), strings.Contains(message, ErrNotConfigured.Error()):
		return httputil.CodeIntegrationNotConfigured, nil
	case strings.HasPrefix(message, "rate limited"):
		if value, ok := strings.CutPrefix(message, "rate limited, retry after "); ok {
			if seconds, err := strconv.Atoi(strings.TrimSuffix(value, "s")); err == nil {
				return httputil.CodeRateLimited, map[string]any{"retry_after": seconds}
			}
		}
		return httputil.CodeRateLimited, nil
	case strings.Contains(message, ErrUnauthorized.Error()):
		return httputil.CodeIntegrationUnauthorized, nil
	case strings.Contains(message, "request failed"):
		return httputil.CodeIntegrationNetworkError, nil
	case strings.Contains(message, "decode response"), strings.Contains(message, "read response"):
		return httputil.CodeIntegrationInvalidResponse, nil
	}
	if match := httpStatusPattern.FindStringSubmatch(message); match != nil {
		status, _ := strconv.Atoi(match[1])
		return httputil.CodeIntegrationHttpError, map[string]any{"status": status}
	}
	return httputil.CodeIntegrationFailed, nil
}

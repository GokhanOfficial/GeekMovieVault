package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// SessionKey isolates Casdoor and admin credentials from earlier local login
// tokens and from the keys used to sign playback URLs and addon identifiers.
func SessionKey(secret, purpose string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(purpose))
	return hex.EncodeToString(mac.Sum(nil))
}

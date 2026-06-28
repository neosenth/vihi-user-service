package service

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// GuestMediaTokenTTL is the lifetime of an anonymous (guest) CDN media token —
// short, since a guest re-mints on demand (and via the player's expiry retry).
const GuestMediaTokenTTL = 45 * time.Minute

// GenerateMediaTokenTTL mints an HS256 CDN media token valid for ttl, returning
// the token and its expiry (unix seconds). The token carries no identity claims
// (only iat/exp) — the CDN media-auth worker verifies signature + expiry only —
// so the same mint serves authenticated and guest callers. Returns ("", 0, nil)
// when no secret is configured (e.g. local dev).
func (s *UserService) GenerateMediaTokenTTL(ttl time.Duration) (string, int64, error) {
	secret := s.config.Media.AuthSecret
	if secret == "" {
		return "", 0, nil
	}
	exp := time.Now().Add(ttl).Unix()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"exp": exp,
		"iat": time.Now().Unix(),
	})
	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		return "", 0, err
	}
	return signed, exp, nil
}

// GenerateMediaToken generates a JWT token for CDN media access (HS256).
// Same pattern as video-service and chat-service; used so clients can load avatar URLs with ?token=.
func (s *UserService) GenerateMediaToken() (string, error) {
	token, _, err := s.GenerateMediaTokenTTL(6 * time.Hour)
	return token, err
}

// GetCDNURL builds the CDN URL for a given S3 object key (e.g. avatars/userID/123_file.jpg).
// If token is provided, it is appended as a query parameter for authenticated access.
func (s *UserService) GetCDNURL(s3Key string, token string) string {
	domain := strings.TrimSpace(s.config.Media.CDNDomain)
	if domain == "" {
		// Fallback: no CDN configured (e.g. local dev); caller may use direct storage URL elsewhere
		return ""
	}
	if !strings.HasPrefix(domain, "http") {
		domain = "https://" + domain
	}
	key := strings.TrimPrefix(s3Key, "/")
	fullURL := fmt.Sprintf("%s/%s", strings.TrimRight(domain, "/"), key)
	if token == "" {
		return fullURL
	}
	u, err := url.Parse(fullURL)
	if err != nil {
		return fullURL
	}
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()
	return u.String()
}

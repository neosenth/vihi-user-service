package service

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// GenerateMediaToken generates a JWT token for CDN media access (HS256).
// Same pattern as video-service and chat-service; used so clients can load avatar URLs with ?token=.
func (s *UserService) GenerateMediaToken() (string, error) {
	secret := s.config.Media.AuthSecret
	if secret == "" {
		return "", nil // No token when not configured (e.g. local dev)
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"exp": time.Now().Add(6 * time.Hour).Unix(),
		"iat": time.Now().Unix(),
	})
	return token.SignedString([]byte(secret))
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

package google

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrInvalidToken  = errors.New("invalid Google ID token")
	ErrExpiredToken  = errors.New("Google ID token expired")
	ErrInvalidIssuer = errors.New("invalid token issuer")
)

// jwksCache holds cached JWKS with thread-safe access
type jwksCache struct {
	mu        sync.RWMutex
	keys      *JWKSet
	expiresAt time.Time
}

type GoogleOAuth struct {
	clientID     string
	clientSecret string
	client       *http.Client
	cache        *jwksCache
	cacheTTL     time.Duration
}

// TokenResponse represents the response from Google's token endpoint
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
}

type GoogleTokenClaims struct {
	Sub           string `json:"sub"`            // Google user ID
	Email         string `json:"email"`          // User email
	EmailVerified bool   `json:"email_verified"` // Email verification status
	Name          string `json:"name"`           // Full name
	GivenName     string `json:"given_name"`     // First name
	FamilyName    string `json:"family_name"`    // Last name
	Picture       string `json:"picture"`        // Profile picture URL
	jwt.RegisteredClaims
}

type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type JWKSet struct {
	Keys []JWK `json:"keys"`
}

func NewGoogleOAuth(clientID, clientSecret string) *GoogleOAuth {
	return &GoogleOAuth{
		clientID:     clientID,
		clientSecret: clientSecret,
		client:       &http.Client{Timeout: 10 * time.Second},
		cache:        &jwksCache{},
		cacheTTL:     1 * time.Hour, // Google rotates keys approximately every 24 hours
	}
}

// VerifyIDToken verifies a Google ID token and returns the claims
func (g *GoogleOAuth) VerifyIDToken(ctx context.Context, idToken string) (*GoogleTokenClaims, error) {
	// Parse token without verification first to get the header
	token, _, err := jwt.NewParser().ParseUnverified(idToken, &GoogleTokenClaims{})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}

	// Get the key ID from token header
	kid, ok := token.Header["kid"].(string)
	if !ok {
		return nil, fmt.Errorf("%w: missing kid in token header", ErrInvalidToken)
	}

	// Fetch Google's public keys
	jwks, err := g.fetchJWKS(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch Google JWKS: %w", err)
	}

	// Find the matching key
	var jwk *JWK
	for _, key := range jwks.Keys {
		if key.Kid == kid {
			jwk = &key
			break
		}
	}
	if jwk == nil {
		return nil, fmt.Errorf("%w: key not found for kid: %s", ErrInvalidToken, kid)
	}

	// Convert JWK to RSA public key
	publicKey, err := jwkToRSAPublicKey(jwk)
	if err != nil {
		return nil, fmt.Errorf("failed to convert JWK to RSA key: %w", err)
	}

	// Parse and verify the token
	claims := &GoogleTokenClaims{}
	_, err = jwt.ParseWithClaims(idToken, claims, func(token *jwt.Token) (interface{}, error) {
		// Verify signing method
		if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return publicKey, nil
	})

	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}

	// Verify issuer
	if claims.Issuer != "https://accounts.google.com" && claims.Issuer != "accounts.google.com" {
		return nil, ErrInvalidIssuer
	}

	// Verify audience (client ID) — token may have one or more audiences
	if len(claims.Audience) == 0 {
		return nil, fmt.Errorf("%w: missing audience", ErrInvalidToken)
	}
	audienceOK := false
	for _, aud := range claims.Audience {
		if aud == g.clientID {
			audienceOK = true
			break
		}
	}
	if !audienceOK {
		return nil, fmt.Errorf("%w: audience mismatch", ErrInvalidToken)
	}

	// Verify expiration
	if claims.ExpiresAt != nil && claims.ExpiresAt.Time.Before(time.Now()) {
		return nil, ErrExpiredToken
	}

	return claims, nil
}

// fetchJWKS fetches Google's JSON Web Key Set with caching
func (g *GoogleOAuth) fetchJWKS(ctx context.Context) (*JWKSet, error) {
	// Check cache first (read lock)
	g.cache.mu.RLock()
	if g.cache.keys != nil && time.Now().Before(g.cache.expiresAt) {
		keys := g.cache.keys
		g.cache.mu.RUnlock()
		return keys, nil
	}
	g.cache.mu.RUnlock()

	// Cache miss or expired - fetch new keys (write lock)
	g.cache.mu.Lock()
	defer g.cache.mu.Unlock()

	// Double-check after acquiring write lock (another goroutine may have refreshed)
	if g.cache.keys != nil && time.Now().Before(g.cache.expiresAt) {
		return g.cache.keys, nil
	}

	req, err := http.NewRequestWithContext(ctx, "GET", "https://www.googleapis.com/oauth2/v3/certs", nil)
	if err != nil {
		return nil, err
	}

	resp, err := g.client.Do(req)
	if err != nil {
		// If fetch fails but we have stale cache, use it
		if g.cache.keys != nil {
			return g.cache.keys, nil
		}
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// If fetch fails but we have stale cache, use it
		if g.cache.keys != nil {
			return g.cache.keys, nil
		}
		return nil, fmt.Errorf("failed to fetch JWKS: status %d", resp.StatusCode)
	}

	var jwks JWKSet
	if err := json.NewDecoder(resp.Body).Decode(&jwks); err != nil {
		return nil, err
	}

	// Update cache
	g.cache.keys = &jwks
	g.cache.expiresAt = time.Now().Add(g.cacheTTL)

	return &jwks, nil
}

// jwkToRSAPublicKey converts a JWK to an RSA public key
func jwkToRSAPublicKey(jwk *JWK) (*rsa.PublicKey, error) {
	// Decode base64url-encoded modulus
	nBytes, err := base64.RawURLEncoding.DecodeString(jwk.N)
	if err != nil {
		return nil, err
	}

	// Decode base64url-encoded exponent
	eBytes, err := base64.RawURLEncoding.DecodeString(jwk.E)
	if err != nil {
		return nil, err
	}

	// Convert exponent bytes to int
	var eInt int
	if len(eBytes) < 4 {
		eInt = int(binary.BigEndian.Uint32(append(make([]byte, 4-len(eBytes)), eBytes...)))
	} else {
		eInt = int(binary.BigEndian.Uint32(eBytes[len(eBytes)-4:]))
	}

	// Create RSA public key
	publicKey := &rsa.PublicKey{
		N: new(big.Int).SetBytes(nBytes),
		E: eInt,
	}

	return publicKey, nil
}

// GetAuthURL generates a Google OAuth authorization URL
func (g *GoogleOAuth) GetAuthURL(redirectURI, state string) string {
	params := map[string]string{
		"client_id":     g.clientID,
		"redirect_uri":  redirectURI,
		"response_type": "code",
		"scope":         "openid email profile",
		"state":         state,
		"access_type":   "offline",
		"prompt":        "consent",
	}

	var queryParts []string
	for key, value := range params {
		queryParts = append(queryParts, fmt.Sprintf("%s=%s", key, value))
	}

	return fmt.Sprintf("https://accounts.google.com/o/oauth2/v2/auth?%s", strings.Join(queryParts, "&"))
}

// ExchangeCodeForToken exchanges an authorization code for tokens
func (g *GoogleOAuth) ExchangeCodeForToken(ctx context.Context, code, redirectURI string) (*TokenResponse, error) {
	// Prepare token request data
	data := fmt.Sprintf(
		"code=%s&client_id=%s&client_secret=%s&redirect_uri=%s&grant_type=authorization_code",
		code, g.clientID, g.clientSecret, redirectURI,
	)

	req, err := http.NewRequestWithContext(ctx, "POST", "https://oauth2.googleapis.com/token", strings.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to create token request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to exchange code for token: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var errResp struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&errResp); err == nil {
			return nil, fmt.Errorf("token exchange failed: %s - %s", errResp.Error, errResp.ErrorDescription)
		}
		return nil, fmt.Errorf("token exchange failed with status: %d", resp.StatusCode)
	}

	var tokenResp TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return nil, fmt.Errorf("failed to decode token response: %w", err)
	}

	return &tokenResp, nil
}

// ExchangeCodeAndVerify exchanges auth code for tokens and verifies the ID token
func (g *GoogleOAuth) ExchangeCodeAndVerify(ctx context.Context, code, redirectURI string) (*GoogleTokenClaims, error) {
	// Exchange code for tokens
	tokenResp, err := g.ExchangeCodeForToken(ctx, code, redirectURI)
	if err != nil {
		return nil, err
	}

	// Verify and parse the ID token
	claims, err := g.VerifyIDToken(ctx, tokenResp.IDToken)
	if err != nil {
		return nil, fmt.Errorf("failed to verify ID token: %w", err)
	}

	return claims, nil
}

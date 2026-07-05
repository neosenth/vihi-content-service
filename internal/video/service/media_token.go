package service

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// GenerateMediaToken generates a JWT token for media access
func (s *VideoService) GenerateMediaToken() (string, error) {
	if s.config.MediaAuthSecret == "" {
		return "", nil // Return empty if no secret configured (dev mode)
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"exp": time.Now().Add(6 * time.Hour).Unix(), // Valid for 6 hours
		"iat": time.Now().Unix(),
	})

	return token.SignedString([]byte(s.config.MediaAuthSecret))
}

// GetCDNURL returns the CDN URL for a given S3 key
func (s *VideoService) GetCDNURL(s3Key string, token string) string {
	domain := s.config.MediaCDNDomain
	if domain == "" {
		// Fallback to S3 URL if no CDN domain configured
		// Note: This presumes the bucket is public if no CDN, or presigned URLs are used elsewhere
		// But in our new architecture, we want to enforce CDN usage.
		// For now, return a placeholder or error if critical?
		// Better: fallback to s3Client.GetMediaBucket() + key if local/dev
		return fmt.Sprintf("https://%s.s3.amazonaws.com/%s", s.s3Client.GetMediaBucket(), s3Key)
	}

	// Ensure domain has scheme
	if !strings.HasPrefix(domain, "http") {
		domain = "https://" + domain
	}

	// Clean key
	key := strings.TrimPrefix(s3Key, "/")

	// Construct URL
	fullURL := fmt.Sprintf("%s/%s", domain, key)

	// Append token if present
	if token != "" {
		u, err := url.Parse(fullURL)
		if err == nil {
			q := u.Query()
			q.Set("token", token)
			u.RawQuery = q.Encode()
			return u.String()
		}
	}

	return fullURL
}

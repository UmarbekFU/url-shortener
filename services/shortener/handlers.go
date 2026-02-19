package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gorilla/mux"
	"github.com/redis/go-redis/v9"
)

const base62Chars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// App holds the shared dependencies for HTTP handlers.
type App struct {
	DB    *sql.DB
	Redis *redis.Client
}

// encodeBase62 converts a byte slice to a Base62-encoded string.
func encodeBase62(data []byte) string {
	if len(data) == 0 {
		return ""
	}

	// Convert bytes to a big integer representation, then repeatedly divide by 62.
	// We work with the raw bytes interpreted as a big-endian unsigned integer.
	// For simplicity, we use a byte-by-byte approach with carry.
	intBytes := make([]byte, len(data))
	copy(intBytes, data)

	var result []byte
	for {
		allZero := true
		for _, b := range intBytes {
			if b != 0 {
				allZero = false
				break
			}
		}
		if allZero {
			break
		}

		var remainder int
		for i := 0; i < len(intBytes); i++ {
			value := remainder*256 + int(intBytes[i])
			intBytes[i] = byte(value / 62)
			remainder = value % 62
		}
		result = append(result, base62Chars[remainder])
	}

	// Reverse the result since we built it in reverse order.
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}

	return string(result)
}

// generateCode generates a short code from a URL by taking the first 7
// characters of the Base62-encoded SHA-256 hash.
func generateCode(originalURL string) string {
	hash := sha256.Sum256([]byte(originalURL))
	encoded := encodeBase62(hash[:])
	if len(encoded) < 7 {
		return encoded
	}
	return encoded[:7]
}

// writeJSON writes a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("failed to encode JSON response", "error", err)
	}
}

// writeError writes a JSON error response with the given status code and message.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// HealthHandler handles GET /health requests and returns the service health status.
func (a *App) HealthHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "healthy",
		"service": "shortener",
	})
}

// ShortenHandler handles POST /api/shorten requests. It validates the input URL,
// generates a short code, stores the mapping in PostgreSQL and Redis, and returns
// the shortened URL.
func (a *App) ShortenHandler(w http.ResponseWriter, r *http.Request) {
	var req ShortenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		slog.Warn("invalid request body", "error", err)
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	req.URL = strings.TrimSpace(req.URL)
	if req.URL == "" {
		writeError(w, http.StatusBadRequest, "url is required")
		return
	}

	parsedURL, err := url.ParseRequestURI(req.URL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		writeError(w, http.StatusBadRequest, "invalid URL: must be a valid http or https URL")
		return
	}

	code := generateCode(req.URL)

	// Check if the code already exists (same URL was shortened before).
	existing, err := GetURLByCode(a.DB, code)
	if err != nil {
		slog.Error("failed to check existing URL", "error", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if existing != nil {
		resp := ShortenResponse{
			Code:        existing.Code,
			ShortURL:    fmt.Sprintf("http://localhost:%s/%s", getPort(), existing.Code),
			OriginalURL: existing.OriginalURL,
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	u, err := CreateURL(a.DB, req.URL, code)
	if err != nil {
		slog.Error("failed to create URL", "error", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	// Cache in Redis (non-blocking; log error but don't fail the request).
	if err := CacheURL(a.Redis, code, req.URL); err != nil {
		slog.Error("failed to cache URL in Redis", "error", err)
	}

	slog.Info("URL shortened", "code", u.Code, "original_url", u.OriginalURL)

	resp := ShortenResponse{
		Code:        u.Code,
		ShortURL:    fmt.Sprintf("http://localhost:%s/%s", getPort(), u.Code),
		OriginalURL: u.OriginalURL,
	}
	writeJSON(w, http.StatusCreated, resp)
}

// GetURLHandler handles GET /api/urls/{code} requests and returns the URL
// details for the given short code.
func (a *App) GetURLHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	code := vars["code"]

	u, err := GetURLByCode(a.DB, code)
	if err != nil {
		slog.Error("failed to get URL", "error", err, "code", code)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if u == nil {
		writeError(w, http.StatusNotFound, "URL not found")
		return
	}

	writeJSON(w, http.StatusOK, u)
}

// RedirectHandler handles GET /{code} requests. It looks up the original URL
// in the Redis cache first (falling back to the database), increments the click
// counter, publishes a click event, and performs a 301 redirect.
func (a *App) RedirectHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	code := vars["code"]

	// Try Redis cache first.
	originalURL, err := GetCachedURL(a.Redis, code)
	if err != nil {
		slog.Error("failed to get cached URL", "error", err, "code", code)
	}

	if originalURL == "" {
		// Fallback to database.
		u, err := GetURLByCode(a.DB, code)
		if err != nil {
			slog.Error("failed to get URL from database", "error", err, "code", code)
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}

		if u == nil {
			writeError(w, http.StatusNotFound, "URL not found")
			return
		}

		originalURL = u.OriginalURL

		// Re-cache the URL in Redis for future lookups.
		if err := CacheURL(a.Redis, code, originalURL); err != nil {
			slog.Error("failed to re-cache URL", "error", err, "code", code)
		}
	}

	// Increment clicks asynchronously (don't block the redirect).
	go func() {
		if err := IncrementClicks(a.DB, code); err != nil {
			slog.Error("failed to increment clicks", "error", err, "code", code)
		}
	}()

	// Publish click event to Redis.
	go func() {
		if err := PublishClickEvent(a.Redis, code); err != nil {
			slog.Error("failed to publish click event", "error", err, "code", code)
		}
	}()

	slog.Info("redirecting", "code", code, "original_url", originalURL)
	http.Redirect(w, r, originalURL, http.StatusMovedPermanently)
}

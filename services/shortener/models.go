package main

import "time"

// URL represents a shortened URL stored in the database.
type URL struct {
	ID          int64     `json:"id"`
	Code        string    `json:"code"`
	OriginalURL string    `json:"original_url"`
	CreatedAt   time.Time `json:"created_at"`
	Clicks      int64     `json:"clicks"`
}

// ShortenRequest represents the incoming request to shorten a URL.
type ShortenRequest struct {
	URL string `json:"url"`
}

// ShortenResponse represents the response after shortening a URL.
type ShortenResponse struct {
	Code        string `json:"code"`
	ShortURL    string `json:"short_url"`
	OriginalURL string `json:"original_url"`
}

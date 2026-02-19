package main

import (
	"database/sql"
	"fmt"
	"log/slog"

	_ "github.com/lib/pq"
)

const createTableSQL = `
CREATE TABLE IF NOT EXISTS urls (
	id SERIAL PRIMARY KEY,
	code VARCHAR(10) UNIQUE NOT NULL,
	original_url TEXT NOT NULL,
	created_at TIMESTAMP DEFAULT NOW(),
	clicks BIGINT DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_urls_code ON urls (code);
`

// InitDB initializes a PostgreSQL database connection, pings it, and runs
// the auto-migration to ensure the urls table exists.
func InitDB(databaseURL string) (*sql.DB, error) {
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	slog.Info("connected to PostgreSQL database")

	if _, err := db.Exec(createTableSQL); err != nil {
		return nil, fmt.Errorf("failed to run migration: %w", err)
	}

	slog.Info("database migration completed")

	return db, nil
}

// CreateURL inserts a new shortened URL into the database and returns the
// created URL record.
func CreateURL(db *sql.DB, originalURL string, code string) (*URL, error) {
	var u URL
	err := db.QueryRow(
		`INSERT INTO urls (code, original_url) VALUES ($1, $2)
		 RETURNING id, code, original_url, created_at, clicks`,
		code, originalURL,
	).Scan(&u.ID, &u.Code, &u.OriginalURL, &u.CreatedAt, &u.Clicks)
	if err != nil {
		return nil, fmt.Errorf("failed to create URL: %w", err)
	}
	return &u, nil
}

// GetURLByCode retrieves a URL record from the database by its short code.
func GetURLByCode(db *sql.DB, code string) (*URL, error) {
	var u URL
	err := db.QueryRow(
		`SELECT id, code, original_url, created_at, clicks FROM urls WHERE code = $1`,
		code,
	).Scan(&u.ID, &u.Code, &u.OriginalURL, &u.CreatedAt, &u.Clicks)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get URL by code: %w", err)
	}
	return &u, nil
}

// IncrementClicks increments the click counter for the URL identified by the
// given short code.
func IncrementClicks(db *sql.DB, code string) error {
	_, err := db.Exec(`UPDATE urls SET clicks = clicks + 1 WHERE code = $1`, code)
	if err != nil {
		return fmt.Errorf("failed to increment clicks: %w", err)
	}
	return nil
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

const cacheTTL = 24 * time.Hour

// clickEvent represents the JSON payload published to the click_events channel.
type clickEvent struct {
	Code      string `json:"code"`
	Timestamp string `json:"timestamp"`
}

// InitRedis initializes a Redis client connection and verifies connectivity
// with a ping.
func InitRedis(redisURL string) (*redis.Client, error) {
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Redis URL: %w", err)
	}

	client := redis.NewClient(opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("failed to ping Redis: %w", err)
	}

	slog.Info("connected to Redis")

	return client, nil
}

// CacheURL stores a shortened URL mapping in Redis with a 24-hour expiry.
func CacheURL(client *redis.Client, code string, originalURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := client.Set(ctx, "url:"+code, originalURL, cacheTTL).Err(); err != nil {
		return fmt.Errorf("failed to cache URL: %w", err)
	}
	return nil
}

// GetCachedURL retrieves a cached URL from Redis by its short code.
// Returns an empty string and nil error if the key does not exist.
func GetCachedURL(client *redis.Client, code string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	val, err := client.Get(ctx, "url:"+code).Result()
	if err == redis.Nil {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to get cached URL: %w", err)
	}
	return val, nil
}

// PublishClickEvent publishes a click event to the "click_events" Redis
// channel with a JSON payload containing the code and current timestamp.
func PublishClickEvent(client *redis.Client, code string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	event := clickEvent{
		Code:      code,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}

	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("failed to marshal click event: %w", err)
	}

	if err := client.Publish(ctx, "click_events", string(payload)).Err(); err != nil {
		return fmt.Errorf("failed to publish click event: %w", err)
	}

	return nil
}

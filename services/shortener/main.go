package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gorilla/mux"
)

// getEnv returns the value of the environment variable named by key, or
// fallback if the variable is not set.
func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

// getPort returns the configured PORT environment variable value, defaulting
// to "8080".
func getPort() string {
	return getEnv("PORT", "8080")
}

func main() {
	// Configure structured JSON logging.
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	slog.Info("starting shortener service")

	// Load configuration from environment variables.
	port := getPort()
	databaseURL := getEnv("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/shortener?sslmode=disable")
	redisURL := getEnv("REDIS_URL", "redis://localhost:6379")

	// Initialize PostgreSQL database.
	db, err := InitDB(databaseURL)
	if err != nil {
		slog.Error("failed to initialize database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	// Initialize Redis client.
	redisClient, err := InitRedis(redisURL)
	if err != nil {
		slog.Error("failed to initialize Redis", "error", err)
		os.Exit(1)
	}
	defer redisClient.Close()

	// Create the application with shared dependencies.
	app := &App{
		DB:    db,
		Redis: redisClient,
	}

	// Set up the router with gorilla/mux.
	router := mux.NewRouter()
	router.HandleFunc("/health", app.HealthHandler).Methods("GET")
	router.HandleFunc("/api/shorten", app.ShortenHandler).Methods("POST")
	router.HandleFunc("/api/urls/{code}", app.GetURLHandler).Methods("GET")
	router.HandleFunc("/{code}", app.RedirectHandler).Methods("GET")

	// Configure the HTTP server.
	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Start the server in a goroutine.
	go func() {
		slog.Info("server listening", "port", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown: wait for SIGINT or SIGTERM.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit

	slog.Info("shutting down server", "signal", sig.String())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("server forced to shutdown", "error", err)
		os.Exit(1)
	}

	slog.Info("server stopped gracefully")
}

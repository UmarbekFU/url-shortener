use axum::{
    extract::{Path, State},
    http::{header, StatusCode},
    response::{IntoResponse, Json, Response},
    routing::get,
    Router,
};
use redis::AsyncCommands;
use serde::{Deserialize, Serialize};
use std::sync::Arc;
use tower_http::cors::CorsLayer;
use tower_http::trace::TraceLayer;
use tracing::{error, info, warn};

// ---------------------------------------------------------------------------
// Shared application state
// ---------------------------------------------------------------------------

struct AppState {
    redis: redis::Client,
    shortener_url: String,
    http_client: reqwest::Client,
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

#[derive(Serialize)]
struct HealthResponse {
    status: &'static str,
    service: &'static str,
}

#[derive(Serialize)]
struct ErrorResponse {
    error: String,
}

#[derive(Deserialize)]
struct ShortenedUrl {
    original_url: String,
}

#[derive(Serialize)]
struct ClickEvent {
    code: String,
    timestamp: String,
}

// ---------------------------------------------------------------------------
// Configuration
// ---------------------------------------------------------------------------

struct Config {
    port: u16,
    redis_url: String,
    shortener_url: String,
}

impl Config {
    fn from_env() -> Self {
        let port = std::env::var("PORT")
            .ok()
            .and_then(|v| v.parse().ok())
            .unwrap_or(8081);

        let redis_url =
            std::env::var("REDIS_URL").unwrap_or_else(|_| "redis://127.0.0.1:6379".to_string());

        let shortener_url = std::env::var("SHORTENER_SERVICE_URL")
            .unwrap_or_else(|_| "http://shortener:8080".to_string());

        Self {
            port,
            redis_url,
            shortener_url,
        }
    }
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

async fn health_check() -> Json<HealthResponse> {
    Json(HealthResponse {
        status: "healthy",
        service: "redirect",
    })
}

async fn redirect_handler(
    State(state): State<Arc<AppState>>,
    Path(code): Path<String>,
) -> Response {
    // 1. Try the Redis cache first.
    match resolve_from_cache(&state, &code).await {
        Ok(Some(url)) => {
            info!(code = %code, source = "cache", "Redirect cache hit");
            publish_click_event(&state, &code).await;
            return build_redirect(&url);
        }
        Ok(None) => {
            info!(code = %code, "Cache miss, querying shortener service");
        }
        Err(e) => {
            warn!(code = %code, error = %e, "Redis read failed, falling back to shortener service");
        }
    }

    // 2. Cache miss – ask the shortener service.
    match resolve_from_shortener(&state, &code).await {
        Ok(Some(url)) => {
            info!(code = %code, source = "shortener", "Resolved URL from shortener service");

            // Best-effort cache write; don't fail the request if Redis is down.
            if let Err(e) = cache_url(&state, &code, &url).await {
                warn!(code = %code, error = %e, "Failed to cache URL in Redis");
            }

            publish_click_event(&state, &code).await;
            build_redirect(&url)
        }
        Ok(None) => {
            info!(code = %code, "Short code not found");
            (
                StatusCode::NOT_FOUND,
                Json(ErrorResponse {
                    error: format!("Short URL '{}' not found", code),
                }),
            )
                .into_response()
        }
        Err(e) => {
            error!(code = %code, error = %e, "Failed to query shortener service");
            (
                StatusCode::INTERNAL_SERVER_ERROR,
                Json(ErrorResponse {
                    error: "Internal server error".to_string(),
                }),
            )
                .into_response()
        }
    }
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

/// Try to fetch the original URL from Redis.
async fn resolve_from_cache(
    state: &AppState,
    code: &str,
) -> Result<Option<String>, redis::RedisError> {
    let mut conn = state.redis.get_multiplexed_async_connection().await?;
    let result: Option<String> = conn.get(format!("url:{}", code)).await?;
    Ok(result)
}

/// Call the shortener service HTTP API.
async fn resolve_from_shortener(
    state: &AppState,
    code: &str,
) -> Result<Option<ShortenedUrl>, reqwest::Error> {
    let url = format!("{}/api/urls/{}", state.shortener_url, code);
    let resp = state.http_client.get(&url).send().await?;

    if resp.status() == reqwest::StatusCode::NOT_FOUND {
        return Ok(None);
    }

    // Propagate any non-success status as an error.
    let resp = resp.error_for_status()?;
    let body: ShortenedUrl = resp.json().await?;
    Ok(Some(body))
}

/// Cache the resolved URL in Redis with a 24-hour TTL.
async fn cache_url(state: &AppState, code: &str, url: &str) -> Result<(), redis::RedisError> {
    let mut conn = state.redis.get_multiplexed_async_connection().await?;
    let key = format!("url:{}", code);
    let ttl_seconds: u64 = 24 * 60 * 60; // 24 hours
    conn.set_ex(key, url, ttl_seconds).await?;
    Ok(())
}

/// Publish a click event to the Redis "click_events" channel (best-effort).
async fn publish_click_event(state: &AppState, code: &str) {
    let event = ClickEvent {
        code: code.to_string(),
        timestamp: chrono_now_iso(),
    };

    let payload = match serde_json::to_string(&event) {
        Ok(p) => p,
        Err(e) => {
            warn!(error = %e, "Failed to serialise click event");
            return;
        }
    };

    let result: Result<(), redis::RedisError> = async {
        let mut conn = state.redis.get_multiplexed_async_connection().await?;
        conn.publish("click_events", &payload).await?;
        Ok(())
    }
    .await;

    if let Err(e) = result {
        warn!(code = %code, error = %e, "Failed to publish click event to Redis");
    }
}

/// Build a 301 permanent redirect response.
fn build_redirect(url: &str) -> Response {
    (StatusCode::MOVED_PERMANENTLY, [(header::LOCATION, url)]).into_response()
}

/// Return the current UTC time in ISO-8601 format without pulling in the
/// `chrono` crate. We lean on the Debug representation of `SystemTime` which
/// is close enough, but for a cleaner result we format manually.
fn chrono_now_iso() -> String {
    // Using std::time – produces e.g. "2025-06-15T12:34:56Z".
    // `humantime` could be used, but keeping deps minimal: we just use the
    // UNIX epoch arithmetic to produce an RFC-3339 timestamp.
    let now = std::time::SystemTime::now();
    let duration = now
        .duration_since(std::time::UNIX_EPOCH)
        .unwrap_or_default();
    let secs = duration.as_secs();

    // Convert seconds since epoch to a UTC datetime string.
    let days = secs / 86400;
    let time_of_day = secs % 86400;
    let hours = time_of_day / 3600;
    let minutes = (time_of_day % 3600) / 60;
    let seconds = time_of_day % 60;

    // Days since 1970-01-01 to year/month/day (civil calendar).
    let (year, month, day) = days_to_ymd(days);

    format!(
        "{:04}-{:02}-{:02}T{:02}:{:02}:{:02}Z",
        year, month, day, hours, minutes, seconds
    )
}

/// Convert days since Unix epoch to (year, month, day).
fn days_to_ymd(days: u64) -> (u64, u64, u64) {
    // Algorithm from Howard Hinnant's `chrono`-compatible date library.
    let z = days + 719468;
    let era = z / 146097;
    let doe = z - era * 146097;
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365;
    let y = yoe + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let y = if m <= 2 { y + 1 } else { y };
    (y, m, d)
}

// ---------------------------------------------------------------------------
// Entrypoint
// ---------------------------------------------------------------------------

#[tokio::main]
async fn main() {
    // Initialise structured JSON logging.
    tracing_subscriber::fmt()
        .json()
        .with_env_filter(
            tracing_subscriber::EnvFilter::try_from_default_env()
                .unwrap_or_else(|_| tracing_subscriber::EnvFilter::new("info")),
        )
        .init();

    let config = Config::from_env();

    info!(
        port = config.port,
        redis_url = %config.redis_url,
        shortener_url = %config.shortener_url,
        "Starting redirect service"
    );

    // Build the Redis client. The multiplexed async connection that we obtain
    // per-request already provides connection pooling under the hood.
    let redis_client = match redis::Client::open(config.redis_url.as_str()) {
        Ok(c) => c,
        Err(e) => {
            error!(error = %e, "Failed to create Redis client");
            std::process::exit(1);
        }
    };

    // Verify connectivity at startup.
    match redis_client.get_multiplexed_async_connection().await {
        Ok(_) => info!("Connected to Redis"),
        Err(e) => {
            warn!(error = %e, "Could not connect to Redis at startup; will retry on requests");
        }
    }

    let http_client = reqwest::Client::builder()
        .timeout(std::time::Duration::from_secs(5))
        .build()
        .expect("failed to build HTTP client");

    let shared_state = Arc::new(AppState {
        redis: redis_client,
        shortener_url: config.shortener_url,
        http_client,
    });

    let app = Router::new()
        .route("/health", get(health_check))
        .route("/{code}", get(redirect_handler))
        .layer(CorsLayer::permissive())
        .layer(TraceLayer::new_for_http())
        .with_state(shared_state);

    let addr = std::net::SocketAddr::from(([0, 0, 0, 0], config.port));
    info!(address = %addr, "Listening");

    let listener = match tokio::net::TcpListener::bind(addr).await {
        Ok(l) => l,
        Err(e) => {
            error!(error = %e, "Failed to bind to address");
            std::process::exit(1);
        }
    };

    // Serve with graceful shutdown.
    if let Err(e) = axum::serve(listener, app)
        .with_graceful_shutdown(shutdown_signal())
        .await
    {
        error!(error = %e, "Server error");
        std::process::exit(1);
    }

    info!("Redirect service shut down gracefully");
}

/// Wait for SIGINT or SIGTERM for graceful shutdown.
async fn shutdown_signal() {
    let ctrl_c = async {
        tokio::signal::ctrl_c()
            .await
            .expect("failed to install Ctrl+C handler");
    };

    #[cfg(unix)]
    let terminate = async {
        tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
            .expect("failed to install SIGTERM handler")
            .recv()
            .await;
    };

    #[cfg(not(unix))]
    let terminate = std::future::pending::<()>();

    tokio::select! {
        _ = ctrl_c => { info!("Received SIGINT, starting graceful shutdown"); },
        _ = terminate => { info!("Received SIGTERM, starting graceful shutdown"); },
    }
}

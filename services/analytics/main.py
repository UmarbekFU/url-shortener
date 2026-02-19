import asyncio
import json
import logging
import os
import signal
import sys
from collections import defaultdict
from datetime import datetime, timezone

import redis.asyncio as aioredis
from fastapi import FastAPI, HTTPException
from fastapi.responses import JSONResponse
from pythonjsonlogger import jsonlogger

# Structured JSON logging setup
logger = logging.getLogger("analytics")
logger.setLevel(logging.INFO)
handler = logging.StreamHandler(sys.stdout)
formatter = jsonlogger.JsonFormatter(
    "%(asctime)s %(name)s %(levelname)s %(message)s",
    rename_fields={"asctime": "timestamp", "levelname": "level"},
)
handler.setFormatter(formatter)
logger.addHandler(handler)

# Configuration
PORT = int(os.getenv("PORT", "8082"))
REDIS_URL = os.getenv("REDIS_URL", "redis://redis:6379")

# In-memory analytics store
# Structure: {code: {"clicks": int, "last_clicked": str, "first_clicked": str, "clicks_by_hour": defaultdict(int)}}
analytics_store: dict = {}

app = FastAPI(title="URL Shortener Analytics Service", version="1.0.0")
redis_client: aioredis.Redis = None
subscriber_task: asyncio.Task = None


async def subscribe_to_clicks():
    """Subscribe to Redis pub/sub click_events channel and process events."""
    global redis_client
    while True:
        try:
            pubsub = redis_client.pubsub()
            await pubsub.subscribe("click_events")
            logger.info("Subscribed to click_events channel")

            async for message in pubsub.listen():
                if message["type"] == "message":
                    try:
                        data = json.loads(message["data"])
                        code = data.get("code", "")
                        timestamp = data.get("timestamp", datetime.now(timezone.utc).isoformat())

                        if code not in analytics_store:
                            analytics_store[code] = {
                                "clicks": 0,
                                "first_clicked": timestamp,
                                "last_clicked": timestamp,
                                "referrers": [],
                            }

                        analytics_store[code]["clicks"] += 1
                        analytics_store[code]["last_clicked"] = timestamp

                        logger.info("Click recorded", extra={"code": code, "total_clicks": analytics_store[code]["clicks"]})
                    except json.JSONDecodeError:
                        logger.error("Failed to decode click event", extra={"raw": str(message["data"])})
        except aioredis.ConnectionError:
            logger.warning("Redis connection lost, reconnecting in 5s...")
            await asyncio.sleep(5)
        except asyncio.CancelledError:
            logger.info("Subscriber task cancelled")
            break
        except Exception as e:
            logger.error(f"Subscriber error: {e}")
            await asyncio.sleep(5)


@app.on_event("startup")
async def startup():
    global redis_client, subscriber_task
    redis_client = aioredis.from_url(REDIS_URL, decode_responses=True)
    await redis_client.ping()
    logger.info("Connected to Redis", extra={"redis_url": REDIS_URL})
    subscriber_task = asyncio.create_task(subscribe_to_clicks())
    logger.info("Analytics service started", extra={"port": PORT})


@app.on_event("shutdown")
async def shutdown():
    global subscriber_task, redis_client
    if subscriber_task:
        subscriber_task.cancel()
        try:
            await subscriber_task
        except asyncio.CancelledError:
            pass
    if redis_client:
        await redis_client.close()
    logger.info("Analytics service shut down")


@app.get("/health")
async def health():
    return {"status": "healthy", "service": "analytics"}


@app.get("/api/analytics/{code}")
async def get_analytics(code: str):
    if code not in analytics_store:
        raise HTTPException(status_code=404, detail=f"No analytics found for code: {code}")

    stats = analytics_store[code]
    return {
        "code": code,
        "clicks": stats["clicks"],
        "first_clicked": stats["first_clicked"],
        "last_clicked": stats["last_clicked"],
    }


@app.get("/api/analytics")
async def get_all_analytics():
    """Return analytics summary for all tracked URLs."""
    summary = []
    for code, stats in analytics_store.items():
        summary.append({
            "code": code,
            "clicks": stats["clicks"],
            "last_clicked": stats["last_clicked"],
        })
    summary.sort(key=lambda x: x["clicks"], reverse=True)
    return {"total_urls_tracked": len(summary), "urls": summary}


if __name__ == "__main__":
    import uvicorn
    uvicorn.run(app, host="0.0.0.0", port=PORT, log_level="info")

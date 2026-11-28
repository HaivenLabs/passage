#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
[ -f .env ] || cp .env.example .env
if [ "${1:-}" = "down" ]; then
  docker compose down
  exit 0
fi
docker compose up --build -d
docker compose ps
echo "Passage is available at http://localhost:8081"
echo "Hosted account UI is available at http://localhost:3020"
echo "Fake email messages are available at GET /api/v1/dev/emails?email=..."

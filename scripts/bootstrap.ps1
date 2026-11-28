param(
  [switch]$Down
)

$ErrorActionPreference = "Stop"
$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo

if (-not (Test-Path ".env")) { Copy-Item ".env.example" ".env" }
if ($Down) {
  docker compose down
  exit 0
}

docker compose up --build -d
docker compose ps
Write-Host "Passage is available at http://localhost:8081"
Write-Host "Hosted account UI is available at http://localhost:3020"
Write-Host "Fake email messages are available at GET /api/v1/dev/emails?email=..."

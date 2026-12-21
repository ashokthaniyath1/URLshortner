# Starts both the relay. Go API (:8080) and Vite frontend (:5173) in separate PowerShell windows.
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path

Write-Host "Starting relay. Go backend on http://localhost:8080 ..." -ForegroundColor Cyan
Start-Process powershell -ArgumentList "-NoExit", "-Command", "cd '$root\backend'; `$env:STORAGE_DRIVER='memory'; go run ./cmd/api"

Write-Host "Starting relay. Vite frontend on http://localhost:5173 ..." -ForegroundColor Cyan
Start-Process powershell -ArgumentList "-NoExit", "-Command", "cd '$root\frontend'; npm run dev"

Write-Host "Done! Open http://localhost:5173 once Vite finishes starting." -ForegroundColor Green

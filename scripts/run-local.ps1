# Builds and starts the 4 bidders and the gateway as plain local processes
# (no Docker needed). Stop them with scripts/stop-local.ps1.
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")
go build -o bin/ ./cmd/...

$ports = @{ fixed = 50051; random = 50052; pacing = 50053; slow = 50054 }
foreach ($name in $ports.Keys) {
    $env:BIDDER_STRATEGY = $name
    $env:BIDDER_ID = $name
    $env:PORT = $ports[$name]
    Start-Process -FilePath "bin/bidder.exe" -NoNewWindow -RedirectStandardError "bin/$name.log"
}
Remove-Item Env:BIDDER_STRATEGY, Env:BIDDER_ID
$env:PORT = 8080
Start-Process -FilePath "bin/gateway.exe" -NoNewWindow -RedirectStandardError "bin/gateway.log"
Start-Sleep -Seconds 1
Invoke-RestMethod http://localhost:8080/healthz
Write-Host "Try: Invoke-RestMethod -Method Post http://localhost:8080/bid -Body '{""ad_slot_id"":""slot-1"",""category"":""sports""}'"

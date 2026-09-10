# Stops the processes started by run-local.ps1 (only binaries from this repo's bin/).
$bin = Join-Path (Resolve-Path (Join-Path $PSScriptRoot "..")) "bin"
Get-Process gateway, bidder -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -like "$bin\*" } |
    Stop-Process

[CmdletBinding()]
param(
    [ValidateSet('smoke','outage','crash','replicas','quorum','load','all')]
    [string]$Profile = 'smoke',
    [ValidateSet('smoke','baseline','normal','high','stress','soak')]
    [string]$Workload = 'smoke',
    [ValidateRange(0,1800)][int]$Seconds = 0,
    [ValidateRange(0,1000)][int]$SustainableRate = 0
)
$ErrorActionPreference = 'Stop'
$tests = @{
    smoke = 'ResilienceSmoke'
    outage = 'BrokerOutage|QueueCapacity|StorageCapacity'
    crash = 'CrashBoundaries'
    replicas = 'ReplicaFailover'
    quorum = 'QuorumFailover'
    load = 'Load'
}
$pattern = if ($Profile -eq 'all') { $tests.Values -join '|' } else { $tests[$Profile] }
$previous = @($env:TEST_LOAD_PROFILE,$env:TEST_LOAD_SECONDS,$env:TEST_SUSTAINABLE_RATE)
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $env:TEST_LOAD_PROFILE = $Workload
    $env:TEST_LOAD_SECONDS = if ($Seconds) { "$Seconds" } else { $null }
    $env:TEST_SUSTAINABLE_RATE = "$SustainableRate"
    $dir = Join-Path (Get-Location) 'test-results'
    New-Item -ItemType Directory -Force $dir | Out-Null
    $report = Join-Path $dir ("{0}-{1}-{2}.jsonl" -f $Profile,$Workload,[guid]::NewGuid())
    Write-Host "Results in $report"
    # Every test validates the local Docker endpoint and owns its own fixtures.
    $writer = [IO.StreamWriter]::new($report,$false,[Text.UTF8Encoding]::new($false))
    try {
        go test '-tags=integration,resilience' -json -count=1 -timeout 14h -run "^Test($pattern)$" ./tests/integration/postgres |
            ForEach-Object {
                $writer.WriteLine($_)
                $event = ConvertFrom-Json -InputObject $_
                if ($event.Output) { Write-Host -NoNewline $event.Output }
            }
        if ($LASTEXITCODE) { throw "Resilience suite failed. See $report" }
    } finally { $writer.Dispose() }
} finally {
    $env:TEST_LOAD_PROFILE,$env:TEST_LOAD_SECONDS,$env:TEST_SUSTAINABLE_RATE = $previous
    Pop-Location
}

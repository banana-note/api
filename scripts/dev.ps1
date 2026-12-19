param([ValidateSet('run','test','migrate','status','tools')][string]$Action = 'run')
$ErrorActionPreference = 'Stop'
Set-Location (Split-Path $PSScriptRoot)
$taskRoot = (Get-Location).Path
New-Item -ItemType Directory -Force -Path .tools/cache,.tools/tmp | Out-Null
$env:GOTOOLCHAIN = 'go1.25.0'
$env:GOCACHE = Join-Path $taskRoot '.tools/cache'
$env:GOTMPDIR = Join-Path $taskRoot '.tools/tmp'
if (Test-Path -LiteralPath .env) {
    Get-Content -LiteralPath .env | ForEach-Object {
        if ($_ -match '^(DATABASE_URL|ALLOWED_ORIGINS)=(.*)$') {
            [Environment]::SetEnvironmentVariable($Matches[1], $Matches[2], 'Process')
        }
    }
}
switch ($Action) {
    'tools' {
        $env:GOBIN = Join-Path $taskRoot '.tools'
        go install -tags 'no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb' github.com/pressly/goose/v3/cmd/goose@v3.27.0
    }
    'run' { go run ./cmd/api }
    'test' { go test ./...; if ($LASTEXITCODE -eq 0) { go vet ./... } }
    { $_ -in 'migrate','status' } {
        $env:GOOSE_DRIVER = 'postgres'
        $env:GOOSE_DBSTRING = $env:DATABASE_URL
        $taskCommand = if ($Action -eq 'migrate') { 'up' } else { 'status' }
        & ./.tools/goose.exe -dir migrations $taskCommand
    }
}
exit $LASTEXITCODE

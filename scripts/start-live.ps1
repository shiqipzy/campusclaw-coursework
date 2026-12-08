param(
    [ValidateRange(1, 65535)][int]$Port = 18084,
    [ValidatePattern('^[a-z0-9_-]+$')][string]$Project = 'campusclaw_live'
)

$ErrorActionPreference = 'Stop'
$secure = Get-Content -LiteralPath (Join-Path $env:LOCALAPPDATA 'CampusClaw/deepseek.dpapi') | ConvertTo-SecureString
$previousKey = [Environment]::GetEnvironmentVariable('AI_API_KEY')
$previousWSLEnv = $env:WSLENV
$repo = Split-Path -Parent $PSScriptRoot
try {
    $env:AI_API_KEY = [Net.NetworkCredential]::new('', $secure).Password
    $env:WSLENV = (@($previousWSLEnv, 'AI_API_KEY/u') | Where-Object { $_ }) -join ':'
    $wslRepo = (wsl -u root -- wslpath -a ($repo.Replace([char]92, [char]47))).Trim()
    $revision = (git -C $repo rev-parse HEAD).Trim()
    wsl -u root --cd $wslRepo -- env "APP_REVISION=$revision" "WEB_PORT=$Port" AI_BASE_URL=https://api.deepseek.com AI_MODEL=deepseek-flash AI_REASONING_EFFORT=high docker compose -p $Project up -d --build --wait
    if ($LASTEXITCODE -ne 0) { throw "Compose exited with code $LASTEXITCODE" }
} finally {
    [Environment]::SetEnvironmentVariable('AI_API_KEY', $previousKey)
    $env:WSLENV = $previousWSLEnv
    $secure.Dispose()
}

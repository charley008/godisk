param([string]$OutputDirectory = 'build')

$ErrorActionPreference = 'Stop'
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDirectory)

Push-Location (Join-Path $PSScriptRoot '..')
try {
    go tool mygo build -platform windows/amd64 -skip-installer -o $output
    if ($LASTEXITCODE -ne 0) { throw "MyGo build failed ($LASTEXITCODE)" }

    $executable = Join-Path $output 'windows-amd64/goDisk.exe'
    go run ./scripts/require-admin $executable
    if ($LASTEXITCODE -ne 0) { throw "Unable to embed administrator requirement ($LASTEXITCODE)" }
} finally {
    Pop-Location
}

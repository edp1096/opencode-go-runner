$ErrorActionPreference = 'Stop'
$oldOS = $env:GOOS
$oldArch = $env:GOARCH
Push-Location $PSScriptRoot
try {
    foreach ($target in @('windows-amd64', 'linux-amd64', 'darwin-arm64')) {
        $env:GOOS, $env:GOARCH = $target.Split('-')
        $name = if ($target -eq 'windows-amd64') { 'runner.exe' } else { "runner-$target" }
        go build -trimpath -o "dist/$name" .
        if ($LASTEXITCODE -ne 0) { throw "Build failed for $target" }
    }
} finally {
    $env:GOOS = $oldOS
    $env:GOARCH = $oldArch
    Pop-Location
}

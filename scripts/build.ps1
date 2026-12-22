param([string]$Version = "dev")

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$targets = @(
    @{ OS = "linux"; Arch = "amd64"; Ext = "" },
    @{ OS = "linux"; Arch = "arm64"; Ext = "" },
    @{ OS = "windows"; Arch = "amd64"; Ext = ".exe" },
    @{ OS = "windows"; Arch = "arm64"; Ext = ".exe" }
)
$saved = @{}
foreach ($name in @("CGO_ENABLED", "GOOS", "GOARCH")) {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name, "Process")
}

try {
    Push-Location $root
    try {
        New-Item -ItemType Directory -Force -Path "dist" | Out-Null
        [Environment]::SetEnvironmentVariable("CGO_ENABLED", "0", "Process")
        foreach ($target in $targets) {
            $name = "media-$($target.OS)-$($target.Arch)$($target.Ext)"
            [Environment]::SetEnvironmentVariable("GOOS", $target.OS, "Process")
            [Environment]::SetEnvironmentVariable("GOARCH", $target.Arch, "Process")
	            & go build -tags nodynamic -trimpath -ldflags "-s -w -X main.version=$Version" -o (Join-Path "dist" $name) ./cmd/media
            if ($LASTEXITCODE -ne 0) {
                throw "go build failed for $name"
            }
        }
    } finally {
        Pop-Location
    }
} finally {
    foreach ($name in $saved.Keys) {
        [Environment]::SetEnvironmentVariable($name, $saved[$name], "Process")
    }
}

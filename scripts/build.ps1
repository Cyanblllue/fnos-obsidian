$ErrorActionPreference = "Stop"

$ProjectRoot = Split-Path -Parent $PSScriptRoot
$SrcDir      = Join-Path $ProjectRoot "src"
$FpkDir      = Join-Path $ProjectRoot "fpk"
$DistDir     = Join-Path $ProjectRoot "dist"
$ToolDir     = Join-Path $env:LOCALAPPDATA "fnos-build-tools"

New-Item -ItemType Directory -Force -Path $ToolDir | Out-Null
New-Item -ItemType Directory -Force -Path $DistDir | Out-Null

# 1. Locate or download Go compiler
$GoExe = $null
if (Get-Command "go" -ErrorAction SilentlyContinue) {
    $GoExe = (Get-Command "go").Source
} elseif (Test-Path (Join-Path $ToolDir "go\bin\go.exe")) {
    $GoExe = Join-Path $ToolDir "go\bin\go.exe"
} else {
    Write-Host "[1/6] Downloading portable Go 1.24.4 toolchain..." -ForegroundColor Cyan
    $GoZip = Join-Path $ToolDir "go.zip"
    curl.exe -L -sS "https://golang.google.cn/dl/go1.24.4.windows-amd64.zip" -o $GoZip
    tar.exe -xf $GoZip -C $ToolDir
    Remove-Item $GoZip -Force
    $GoExe = Join-Path $ToolDir "go\bin\go.exe"
}
Write-Host "[1/6] Using Go: $(& $GoExe version)" -ForegroundColor Green

# 2. Locate or download official fnpack
$FnpackExe = Join-Path $ToolDir "fnpack.exe"
if (-not (Test-Path $FnpackExe)) {
    Write-Host "[2/6] Downloading official fnpack 1.3.4..." -ForegroundColor Cyan
    Invoke-WebRequest -Uri "https://static2.fnnas.com/fnpack/fnpack-1.3.4-windows-amd64" -OutFile $FnpackExe -UseBasicParsing
}
Write-Host "[2/6] Using fnpack: $FnpackExe" -ForegroundColor Green

# 3. Run unit tests
Write-Host "[3/6] Running Go unit tests..." -ForegroundColor Cyan
Push-Location $SrcDir
try {
    & $GoExe test ./...
    if ($LASTEXITCODE -ne 0) { throw "Unit tests failed" }

    # 4. Generate Obsidian PNG icons
    Write-Host "[4/6] Generating Obsidian PNG icons (64x64 & 256x256)..." -ForegroundColor Cyan
    & $GoExe run ./cmd/genicons --fpk-dir $FpkDir
    if ($LASTEXITCODE -ne 0) { throw "Icon generation failed" }

    # 5. Cross-compile Linux amd64 static binaries
    Write-Host "[5/6] Cross-compiling static Linux amd64 binaries (obsidian-server & index.cgi)..." -ForegroundColor Cyan
    $ServerOut = Join-Path $FpkDir "app\server\obsidian-server"
    $CgiOut    = Join-Path $FpkDir "app\ui\index.cgi"
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $ServerOut) | Out-Null
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $CgiOut) | Out-Null

    $env:CGO_ENABLED = "0"
    $env:GOOS        = "linux"
    $env:GOARCH      = "amd64"

    & $GoExe build -trimpath -ldflags="-s -w" -o $ServerOut ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw "Failed to build obsidian-server" }

    & $GoExe build -trimpath -ldflags="-s -w" -o $CgiOut ./cmd/cgi
    if ($LASTEXITCODE -ne 0) { throw "Failed to build index.cgi" }
} finally {
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Pop-Location
}

# Normalize all fpk text & shell files to UTF-8 (no BOM) + Unix LF line endings
$Utf8NoBom = New-Object System.Text.UTF8Encoding($false)
$TextTargets = @(Join-Path $FpkDir "manifest") +
    (Get-ChildItem -Path (Join-Path $FpkDir "cmd") -File | ForEach-Object { $_.FullName }) +
    (Get-ChildItem -Path (Join-Path $FpkDir "config") -File | ForEach-Object { $_.FullName }) +
    (Get-ChildItem -Path (Join-Path $FpkDir "wizard") -File | ForEach-Object { $_.FullName }) +
    @(Join-Path $FpkDir "app\ui\config")

foreach ($tf in $TextTargets) {
    if (Test-Path $tf) {
        $raw = [System.IO.File]::ReadAllText($tf, $Utf8NoBom)
        $lf  = $raw -replace "`r`n", "`n" -replace "`r", "`n"
        [System.IO.File]::WriteAllText($tf, $lf, $Utf8NoBom)
    }
}

# 6. Build .fpk package using fnpack and normalize Linux POSIX permissions (0755/0644)
Write-Host "[6/6] Packing obsidian.fpk with official fnpack & normalizing Linux POSIX permissions..." -ForegroundColor Cyan
$StageOut = Join-Path $ToolDir "fpk-stage"
Remove-Item -Recurse -Force $StageOut -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $StageOut | Out-Null

Push-Location $StageOut
try {
    & $FnpackExe build --nosign -d $FpkDir
    if ($LASTEXITCODE -ne 0) { throw "fnpack build failed" }
} finally {
    Pop-Location
}

$StagedFpk = Get-ChildItem -Path $StageOut -Filter "*.fpk" | Select-Object -First 1
if (-not $StagedFpk) {
    throw "fnpack did not generate .fpk in $StageOut"
}

Push-Location $SrcDir
try {
    & $GoExe run ./cmd/fixfpk --fpk $StagedFpk.FullName
    if ($LASTEXITCODE -ne 0) { throw "fixfpk permission normalization failed" }
} finally {
    Pop-Location
}

$DestFpk = Join-Path $DistDir "obsidian.fpk"
Copy-Item -Path $StagedFpk.FullName -Destination $DestFpk -Force
$BuiltFpk = Get-Item $DestFpk

Write-Host ""
Write-Host "Build Succeeded!" -ForegroundColor Green
Write-Host "Output FPK  : $($BuiltFpk.FullName)" -ForegroundColor Yellow
Write-Host "Package Size: $([Math]::Round($BuiltFpk.Length / 1MB, 2)) MB" -ForegroundColor Yellow

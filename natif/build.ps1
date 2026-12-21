# Compile Prisme (sans Electron) et son installeur dans natif\dist :
#   Prisme.exe, Prisme-Setup.exe et latest.yml (le fichier lu par les mises à jour automatiques).
# Ne tourne jamais pendant une partie de Rocket League (compiler fait ramer le PC).
#
#   powershell -ExecutionPolicy Bypass -File natif\build.ps1            # tout
#   powershell -ExecutionPolicy Bypass -File natif\build.ps1 -AppOnly   # seulement Prisme.exe
#   powershell -ExecutionPolicy Bypass -File natif\build.ps1 -Test      # vet + auto-tests (rien ne change au PC)
# Contrôles sans rien afficher (réglages jetables) :
#   dist\Prisme.exe --smoke --out f.txt     chaque page, erreurs, RAM stable
#   dist\Prisme.exe --ram --out f.txt       RAM fenêtre ouverte puis dans la zone de notification
#   dist\Prisme.exe --shots <dossier>       une image PNG par page (fenêtre hors de l'écran, jamais activée)
#     ... --shots-size 1567x695              même chose avec une page de cette taille (px CSS)
#     ... --smoke-theme hiver                 --smoke / --ram / --shots avec ce thème
#     ... --smoke-set '{"hud":{...}}'      --smoke / --ram / --shots avec ces réglages
#     ... --smoke-exclusive "Rocket League"   pages comme si ce jeu était en plein écran exclusif
param([switch]$AppOnly, [switch]$Test, [switch]$Force)

$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$root = Split-Path -Parent $here
# Go vérifié (sha256) : jamais celui de F:\bin, abîmé.
$go = Join-Path $env:USERPROFILE 'sdk\go\bin\go.exe'
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'

if (-not $Force -and (Get-Process -Name RocketLeague -ErrorAction SilentlyContinue)) {
  Write-Host 'Rocket League tourne : compilation remise à plus tard.'
  exit 2
}
if (-not (Test-Path $go)) { throw "Go introuvable : $go" }

$version = ([regex]::Match((Get-Content -Raw (Join-Path $here 'app.go')), 'appVersion\s*=\s*"([0-9.]+)"')).Groups[1].Value
if (-not $version) { throw 'Version introuvable dans app.go' }
Write-Host "Prisme $version"

# Pages (mêmes fichiers que l'appli Electron) et icônes, intégrées dans l'exe.
$ui = Join-Path $here 'ui'
if (Test-Path $ui) { Remove-Item -Recurse -Force $ui }
Copy-Item -Recurse (Join-Path $root 'src') $ui
$assets = Join-Path $here 'assets'
New-Item -ItemType Directory -Force $assets | Out-Null
Copy-Item -Force (Join-Path $root 'build\icon.png') $assets
Copy-Item -Force (Join-Path $root 'build\tray.png') $assets

$dist = Join-Path $here 'dist'
New-Item -ItemType Directory -Force $dist | Out-Null
$winres = 'github.com/tc-hib/go-winres@v0.3.3'
$ldflags = '-H windowsgui -s -w'

Push-Location $here
try {
  # L'installeur intègre Prisme.exe : une place vide suffit tant qu'il n'est pas compilé.
  $payloadExe = Join-Path $here 'installer\payload\Prisme.exe'
  if (-not (Test-Path $payloadExe)) {
    New-Item -ItemType Directory -Force (Split-Path $payloadExe) | Out-Null
    New-Item -ItemType File $payloadExe | Out-Null
  }
  & $go mod tidy
  if ($LASTEXITCODE) { throw 'Modules Go introuvables (connexion ?)' }
  if ($Test) {
    # L'installeur se teste dans un dossier jetable (payload\Prisme.exe vide = test sauté : compiler d'abord).
    & $go vet -unsafeptr=false . .\installer
    if ($LASTEXITCODE) { throw 'go vet a trouvé des problèmes' }
    & $go test -p 1 -count=1 -v . .\installer  # l'un après l'autre : même branche de registre de test
    exit $LASTEXITCODE
  }
  & $go run $winres make --in winres\winres.json --out rsrc --arch amd64 --product-version $version --file-version $version
  if ($LASTEXITCODE) { throw 'Ressources (icône, manifeste) impossibles' }
  & $go build -trimpath -ldflags $ldflags -o (Join-Path $dist 'Prisme.exe') .
  if ($LASTEXITCODE) { throw 'Compilation de Prisme impossible' }
  if ($AppOnly) { return }

  $payload = Join-Path $here 'installer\payload'
  New-Item -ItemType Directory -Force $payload | Out-Null
  Copy-Item -Force (Join-Path $dist 'Prisme.exe') (Join-Path $payload 'Prisme.exe')
  Push-Location (Join-Path $here 'installer')
  try {
    & $go run $winres make --in winres\winres.json --out rsrc --arch amd64 --product-version $version --file-version $version
    if ($LASTEXITCODE) { throw 'Ressources de l''installeur impossibles' }
  } finally { Pop-Location }
  $setup = Join-Path $dist 'Prisme-Setup.exe'
  & $go build -trimpath -ldflags "$ldflags -X main.version=$version" -o $setup .\installer
  if ($LASTEXITCODE) { throw 'Compilation de l''installeur impossible' }

  # latest.yml : même format qu'electron-builder, donc les anciennes versions savent le lire.
  $bytes = [IO.File]::ReadAllBytes($setup)
  $sha = [Convert]::ToBase64String([Security.Cryptography.SHA512]::Create().ComputeHash($bytes))
  $date = (Get-Date).ToUniversalTime().ToString("yyyy-MM-dd'T'HH:mm:ss.fff'Z'")
  $yml = @"
version: $version
files:
  - url: Prisme-Setup.exe
    sha512: $sha
    size: $($bytes.Length)
path: Prisme-Setup.exe
sha512: $sha
releaseDate: '$date'
"@
  [IO.File]::WriteAllText((Join-Path $dist 'latest.yml'), $yml.Replace("`r`n", "`n") + "`n")
  Get-ChildItem $dist | Select-Object Name, @{ n = 'Mo'; e = { [math]::Round($_.Length / 1MB, 1) } } | Format-Table -AutoSize
} finally { Pop-Location }

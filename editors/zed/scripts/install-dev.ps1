# Builds a throwaway dev copy of the C/AL Zed extension for "zed: install dev extension".
#
# Zed fetches the grammar from [grammars.cal] in extension.toml by repository + rev.
# Inside this monorepo the committed rev is not known until the change is committed,
# so the dev copy points the grammar at this local repository (file:/// URL) and pins
# it to the current HEAD SHA. languages/, extension.toml, Cargo.toml and src/ (the Rust
# LSP client, built by Zed on install; needs rustup) are copied into -OutDir; nothing
# tracked by git is modified. With -GrammarOnly only LICENSE, languages/ and extension.toml are
# copied and the [language_servers.prereviewcal] section is removed, so no Rust is needed.
#
# Compatible with Windows PowerShell 5.1 and PowerShell 7+.

[CmdletBinding()]
param(
    [string]$OutDir = (Join-Path $env:TEMP 'prereviewcal-zed-dev'),
    [switch]$GrammarOnly
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$MarkerName = '.prereviewcal-zed-dev'

function Invoke-Git {
    param(
        [string]$Dir,
        [string[]]$GitArgs
    )
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $output = & git -C $Dir @GitArgs 2>&1
        $code = $LASTEXITCODE
    }
    finally {
        $ErrorActionPreference = $previous
    }
    return [pscustomobject]@{
        ExitCode = $code
        Output   = ((@($output) | ForEach-Object { "$_" }) -join "`n").Trim()
    }
}

function Write-Utf8NoBom {
    param(
        [string]$Path,
        [string[]]$Lines
    )
    $encoding = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllLines($Path, $Lines, $encoding)
}

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$zedDir = Split-Path -Parent $scriptDir

if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
    throw 'git was not found in PATH.'
}

$top = Invoke-Git -Dir $zedDir -GitArgs @('rev-parse', '--show-toplevel')
if ($top.ExitCode -ne 0 -or [string]::IsNullOrEmpty($top.Output)) {
    throw "Not inside a git repository: $zedDir"
}
$repoRoot = $top.Output

$grammarParser = Join-Path $repoRoot 'editors/tree-sitter-cal/src/parser.c'
if (-not (Test-Path -LiteralPath $grammarParser)) {
    throw "Grammar is not generated: $grammarParser is missing. Run 'tree-sitter generate --abi 14' in editors/tree-sitter-cal."
}

$headSha = (Invoke-Git -Dir $repoRoot -GitArgs @('rev-parse', '--verify', 'HEAD')).Output
if ($headSha -notmatch '^[0-9a-f]{40}$') {
    throw "Could not read HEAD SHA (got '$headSha')."
}

$headHasGrammar = Invoke-Git -Dir $repoRoot -GitArgs @('cat-file', '-e', "HEAD:editors/tree-sitter-cal/src/parser.c")
if ($headHasGrammar.ExitCode -ne 0) {
    throw "HEAD ($headSha) does not contain editors/tree-sitter-cal/src/parser.c. Commit the grammar first: Zed clones the grammar at this rev."
}

$grammarDirty = (Invoke-Git -Dir $repoRoot -GitArgs @('status', '--porcelain', '--', 'editors/tree-sitter-cal')).Output
if ($grammarDirty) {
    Write-Warning "Uncommitted changes in editors/tree-sitter-cal. Zed will build the grammar from HEAD $headSha, not from your working tree. Commit them to test grammar changes."
}

$fileUri = 'file:///' + ($repoRoot -replace '\\', '/')
$probe = Invoke-Git -Dir $repoRoot -GitArgs @('ls-remote', $fileUri, 'HEAD')
if ($probe.ExitCode -ne 0) {
    throw "git cannot read the repository via $fileUri : $($probe.Output)"
}

$extSource = Join-Path $zedDir 'extension.toml'
$langSource = Join-Path (Join-Path $zedDir 'languages') 'cal'
if (-not (Test-Path -LiteralPath $extSource) -or -not (Test-Path -LiteralPath $langSource)) {
    throw "Missing extension.toml or languages/cal under $zedDir"
}

$OutDir = [System.IO.Path]::GetFullPath($OutDir)
$markerPath = Join-Path $OutDir $MarkerName
if (Test-Path -LiteralPath $OutDir) {
    if (-not (Test-Path -LiteralPath $markerPath)) {
        throw "'$OutDir' exists and was not created by this script (no $MarkerName marker). Choose another -OutDir."
    }
    Remove-Item -LiteralPath $OutDir -Recurse -Force
}
New-Item -ItemType Directory -Path $OutDir -Force | Out-Null

$outLanguages = Join-Path $OutDir 'languages'
New-Item -ItemType Directory -Path $outLanguages -Force | Out-Null
Copy-Item -LiteralPath (Join-Path $repoRoot 'LICENSE') -Destination $OutDir -Force
Copy-Item -LiteralPath $langSource -Destination $outLanguages -Recurse -Force

if (-not $GrammarOnly) {
    $cargoSource = Join-Path $zedDir 'Cargo.toml'
    $srcSource = Join-Path $zedDir 'src'
    if (-not (Test-Path -LiteralPath $cargoSource) -or -not (Test-Path -LiteralPath $srcSource)) {
        throw "Missing Cargo.toml or src/ under $zedDir (use -GrammarOnly for a grammar-only install)."
    }
    Copy-Item -LiteralPath $cargoSource -Destination $OutDir -Force
    Copy-Item -LiteralPath $srcSource -Destination $OutDir -Recurse -Force
}

$lines = [System.IO.File]::ReadAllLines($extSource, [System.Text.Encoding]::UTF8)
$rewritten = New-Object System.Collections.Generic.List[string]
$inGrammar = $false
$inLanguageServer = $false
$setRepo = $false
$setRev = $false
foreach ($line in $lines) {
    if ($line -match '^\s*\[') {
        $inGrammar = ($line.Trim() -eq '[grammars.cal]')
        $inLanguageServer = ($line.Trim() -eq '[language_servers.prereviewcal]')
    }
    if ($GrammarOnly -and $inLanguageServer) {
        continue
    }
    if ($inGrammar -and $line -match '^\s*repository\s*=') {
        $rewritten.Add("repository = `"$fileUri`"")
        $setRepo = $true
        continue
    }
    if ($inGrammar -and $line -match '^\s*rev\s*=') {
        $rewritten.Add("rev = `"$headSha`"")
        $setRev = $true
        continue
    }
    $rewritten.Add($line)
}
if (-not ($setRepo -and $setRev)) {
    throw "[grammars.cal] section with repository and rev not found in $extSource"
}
$outExt = Join-Path $OutDir 'extension.toml'
Write-Utf8NoBom -Path $outExt -Lines $rewritten.ToArray()

Write-Utf8NoBom -Path $markerPath -Lines @(
    "source=$repoRoot",
    "rev=$headSha",
    "created=$((Get-Date).ToString('s'))"
)

$generated = [System.IO.File]::ReadAllText($outExt)
if ($generated -notmatch [regex]::Escape("repository = `"$fileUri`"") -or $generated -notmatch "rev = `"$headSha`"") {
    throw "Generated extension.toml does not contain the expected grammar source."
}
if ($GrammarOnly -and $generated -match '\[language_servers\.') {
    throw "Generated extension.toml still contains a language server section in -GrammarOnly mode."
}
$requiredFiles = @('config.toml', 'highlights.scm', 'outline.scm', 'brackets.scm', 'indents.scm', 'injections.scm', 'folds.scm', 'textobjects.scm')
foreach ($name in $requiredFiles) {
    if (-not (Test-Path -LiteralPath (Join-Path (Join-Path $outLanguages 'cal') $name))) {
        throw "Missing languages/cal/$name in the dev copy."
    }
}
if (-not $GrammarOnly) {
    $outCargo = Join-Path $OutDir 'Cargo.toml'
    $outLib = Join-Path (Join-Path $OutDir 'src') 'lib.rs'
    if (-not (Test-Path -LiteralPath $outCargo) -or -not (Test-Path -LiteralPath $outLib)) {
        throw 'Missing Cargo.toml or src/lib.rs in the dev copy.'
    }
}

Write-Host ''
Write-Host "Dev extension ready: $OutDir"
Write-Host "  mode: $(if ($GrammarOnly) { 'grammar only (no LSP)' } else { 'grammar + LSP (Zed builds the Rust extension; needs rustup)' })"
Write-Host "  grammar repository: $fileUri"
Write-Host "  grammar rev (HEAD): $headSha"
Write-Host ''
Write-Host 'Install in Zed (Windows):'
Write-Host '  1. Открой палитру команд (ctrl-shift-p) и выполни: zed: install dev extension'
Write-Host "  2. Выбери папку: $OutDir"
Write-Host '  3. В корне проекта NAV выполни prereviewcal zed --write и открой объект.'
Write-Host '  4. Диагностика: палитра команд -> zed: open log'
Write-Host ''
Write-Host 'После изменения грамматики закоммить её, запусти скрипт снова и переустанови dev extension.'

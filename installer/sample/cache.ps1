# Keep a reused practice drawing tied to the generator and the practice glossary.
# This is a cache check, not a signature. Never embed a drawing from a project.
function Get-CADTransPracticeInputs {
    $record = [ordered]@{}
    foreach ($name in 'MakeSample.cs','generate.ps1','terms.tsv') {
        $record[$name] = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $PSScriptRoot $name)).Hash
    }
    return $record
}

function Write-CADTransPracticeRecord([string]$Drawing) {
    $record = Get-CADTransPracticeInputs
    $record['drawing'] = (Get-FileHash -Algorithm SHA256 -LiteralPath $Drawing).Hash
    [System.IO.File]::WriteAllText("$Drawing.json", ($record | ConvertTo-Json), [Text.UTF8Encoding]::new($false))
}

function Read-CADTransPractice([string]$Drawing) {
    if (!$Drawing -or !(Test-Path -LiteralPath "$Drawing.json" -PathType Leaf)) { return }
    try {
        $record = Get-Content -LiteralPath "$Drawing.json" -Raw -Encoding utf8 | ConvertFrom-Json -AsHashtable
        $inputs = Get-CADTransPracticeInputs
        foreach ($name in $inputs.Keys) {
            if ($inputs[$name] -ne $record[$name]) { return }
        }
        $file = Get-Item -LiteralPath $Drawing -ErrorAction Stop
        if ($file.Length -lt 6 -or $file.Length -gt 4MB) { return }
        $bytes = [System.IO.File]::ReadAllBytes($file.FullName)
        if ([Text.Encoding]::ASCII.GetString($bytes,0,6) -ne 'AC1027') { return }
        if ([Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($bytes)) -ne $record['drawing']) { return }
        return [Convert]::ToBase64String($bytes)
    } catch {
        # Missing or incomplete records are handled by the same clean build.
        return
    }
}

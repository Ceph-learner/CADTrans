# Run once on the build machine, before the offline installer build.
[CmdletBinding()]
param([string]$PackageCache=(Join-Path (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent) 'tools\refs'))
$ErrorActionPreference='Stop'
$cache=[IO.Directory]::CreateDirectory($PackageCache).FullName
$hashes=Get-Content -LiteralPath (Join-Path $PSScriptRoot 'sdk-hashes.json') -Raw | ConvertFrom-Json
foreach($pair in $hashes.PSObject.Properties) {
    $key=$pair.Name
    if($key -notmatch '^([a-z0-9.]+?)\.(\d+\.\d+\.\d+)$' -or $pair.Value.Length -ne 64) {throw "Invalid pinned package $key"}
    $id=$Matches[1]
    $version=$Matches[2]
    $path=Join-Path $cache "$key.nupkg"
    if(Test-Path -LiteralPath $path -PathType Leaf) {
        if((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $pair.Value){throw "Unrecognized cached package: $key"}
        Write-Output "Verified $key"
        continue
    }
    $uri="https://api.nuget.org/v3-flatcontainer/$id/$version/$key.nupkg"
    $temp=Join-Path $cache ([Guid]::NewGuid().ToString('N')+'.partial')
    try {
        Invoke-WebRequest -Uri $uri -OutFile $temp -UseBasicParsing
        if((Get-FileHash -LiteralPath $temp -Algorithm SHA256).Hash -ne $pair.Value){throw "Digest mismatch: $key"}
        [IO.File]::Move($temp,$path)
        Write-Output "Downloaded and verified $key"
    } finally {
        if(Test-Path -LiteralPath $temp -PathType Leaf){Remove-Item -LiteralPath $temp}
    }
}

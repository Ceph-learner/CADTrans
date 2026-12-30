# Compile the same source against each AutoCAD managed API, offline.
# The installer receives our plug-ins only, never SDK libraries.
[CmdletBinding()]
param(
  [Parameter(Mandatory=$true)][string]$PackageCache,
  [Parameter(Mandatory=$true)][string]$GeneratedSource
)
$ErrorActionPreference='Stop'
$cache=(Resolve-Path -LiteralPath $PackageCache).Path
$hashes=Get-Content -LiteralPath (Join-Path $PSScriptRoot 'sdk-hashes.json') -Raw | ConvertFrom-Json
$outDir=[IO.Directory]::CreateDirectory((Join-Path (Split-Path $GeneratedSource -Parent) 'native')).FullName
Add-Type -AssemblyName System.IO.Compression.FileSystem
# Extract only from packages whose complete archive digest is pinned.
foreach($pair in $hashes.PSObject.Properties){
    $key=$pair.Name
    $archive=Join-Path $cache "$key.nupkg"
    if((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $pair.Value){throw "SDK 比对失败 $key"}
    $zip=[IO.Compression.ZipFile]::OpenRead($archive)
    try{
        foreach($entry in $zip.Entries) {
            if($entry.FullName -notmatch '^(lib/[^/]+/ac(core|db)mgd\.dll|tasks/netcore/bincore/[\w.]+\.(dll|json)|ref/[^/]+/[\w.]+\.dll)$'){continue}
            $dest=Join-Path (Join-Path $outDir $key) $entry.FullName
            [IO.Directory]::CreateDirectory((Split-Path $dest -Parent)) | Out-Null
            [IO.Compression.ZipFileExtensions]::ExtractToFile($entry,$dest,$true)
        }
    } finally {$zip.Dispose()}
}
$csc=Join-Path $outDir 'microsoft.net.compilers.toolset.4.11.0\tasks\netcore\bincore\csc.dll'
$lines=@("package main","func init(){")
foreach($major in @(22,23,24,25,26)){
    $dll=Join-Path $outDir "CADTrans.R$major.dll"
    $db=(Get-ChildItem -Path (Join-Path $outDir "autocad.net.model.$major.0.0\lib\*\AcDbMgd.dll") | Select-Object -First 1).FullName
    $core=(Get-ChildItem -Path (Join-Path $outDir "autocad.net.core.$major.0.0\lib\*\AcCoreMgd.dll") | Select-Object -First 1).FullName
    if(!$core -or !$db){throw "没有找到 AutoCAD $major 所需的编译引用"}
    $base=@('/nologo','/target:library','/platform:x64','/optimize+','/codepage:65001',"/r:$db","/r:$core","/out:$dll",(Join-Path $PSScriptRoot 'TableBridge.cs'), (Join-Path $PSScriptRoot 'Clearance.cs'))
    if($major -lt 25){
        & (Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe') @base
    }else{
        $tfm=if($major -eq 25){'8.0'}else{'10.0'}
        $refs=Get-ChildItem -Path (Join-Path $outDir "microsoft.netcore.app.ref.$tfm.0\ref\net$tfm\*.dll") | ForEach-Object {"/r:"+$_.FullName}
        & dotnet $csc /nostdlib+ /deterministic+ @refs @base
    }
    if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $dll)){throw "AutoCAD $major 组件编译失败"}
    $b64=[Convert]::ToBase64String([IO.File]::ReadAllBytes($dll))
    $lines+=('embeddedTables['+$major+']="'+$b64+'"')
}
$lines+='}'
[IO.File]::WriteAllLines($GeneratedSource,$lines,[Text.UTF8Encoding]::new($false))

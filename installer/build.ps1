[CmdletBinding()]
param(
    [string]$Acad = 'C:\Program Files\Autodesk\AutoCAD 2024',
    [string]$ISCC,
    [string]$WinRes,
    [string]$SampleDWG,
    [string]$SdkPackageCache,
    [string]$DesktopCompiler,
    [string]$WebView2Cache,
    [switch]$Native2024Only,
    [string]$BuildRoot,
    [string]$OutputDir,
    [ValidatePattern('^\d+\.\d+\.\d+$')][string]$TestVersion,
    [switch]$SkipTest
)
$ErrorActionPreference='Stop'
$root=Split-Path $PSScriptRoot -Parent
$parent=Split-Path $root -Parent
if(!$BuildRoot){ $BuildRoot=Join-Path $parent 'build' }
if(!$OutputDir){ $OutputDir=Join-Path $BuildRoot 'packages' }
if(!$ISCC){ $ISCC=Join-Path $parent 'tools\inno\ISCC.exe' }
if(!$WinRes){ $WinRes=Join-Path $parent 'tools\go-winres.exe' }
foreach ($binary in @($ISCC,$WinRes)) {
    if(!(Test-Path -LiteralPath $binary -PathType Leaf)){throw "找不到构建工具 $binary"}
}
$ISCC=(Resolve-Path -LiteralPath $ISCC).Path
$WinRes=(Resolve-Path -LiteralPath $WinRes).Path
$raw=[IO.File]::ReadAllText((Join-Path $root 'main.go'))
$version=[regex]::Match($raw,'const appVersion = "(\d+\.\d+\.\d+)"').Groups[1].Value
if(!$version){ throw '没有读取到软件版本' }
if($TestVersion) {
    $raw=$raw.Replace('const appVersion = "'+$version+'"','const appVersion = "'+$TestVersion+'"')
    $version=$TestVersion
}
$buildDir=[IO.Directory]::CreateDirectory((Join-Path $BuildRoot ("v$version-"+[Guid]::NewGuid().ToString('N').Substring(0,8)))).FullName
$source=[IO.Directory]::CreateDirectory((Join-Path $buildDir 'source')).FullName
$package=[IO.Directory]::CreateDirectory((Join-Path $buildDir 'package')).FullName
$output=[IO.Directory]::CreateDirectory($OutputDir).FullName
Push-Location -LiteralPath $root
try {
    if(!$SkipTest) {
        & go vet ./... | Out-Host
        if($LASTEXITCODE -ne 0){throw 'go vet 失败'}
        & go test -count=1 ./... | Out-Host
        if($LASTEXITCODE -ne 0){throw 'go test 失败'}
    }
    # Build with updated version resources in isolation. Keep the repository's
    # ordinary development icon intact and never package a runtime data folder.
    $inputs=Get-ChildItem -LiteralPath $root -File | Where-Object {($_.Extension -eq '.go' -and $_.Name -notlike '*_test.go') -or $_.Name -in @('go.mod','go.sum','cadtr.lsp')}
    foreach($file in $inputs){ Copy-Item -LiteralPath $file.FullName -Destination $source }
    # Mirror the exact go:embed list, including the font license.
    $webFiles=[regex]::Matches([IO.File]::ReadAllText((Join-Path $root 'server.go')), '(?m)^//go:embed (web/[^\r\n]+)\r?$' )
    if(!$webFiles.Count){throw '没有找到静态文件列表'}
    foreach($line in $webFiles){
        foreach($webFile in ($line.Groups[1].Value -split '\s+')){
            if($webFile -notmatch '^web/(?:fonts/)?[\w-]+\.(?:woff|html|js|ico|png|css|txt)$'){throw "静态文件列表不正确 $webFile"}
            $dest=Join-Path $source $webFile
            [IO.Directory]::CreateDirectory((Split-Path $dest -Parent)) | Out-Null
            Copy-Item -LiteralPath (Join-Path $root $webFile) -Destination $dest
        }
    }
    [IO.File]::WriteAllText((Join-Path $source 'main.go'),$raw,[Text.UTF8Encoding]::new($false))
    . (Join-Path $PSScriptRoot 'sample\cache.ps1')
    $practice=Read-CADTransPractice -Drawing $SampleDWG
    if(!$practice) {
        if($SampleDWG) { Write-Warning '练习图缺少当前版本的生成记录或内容已变，将从空白图重新生成。' }
        $SampleDWG=& (Join-Path $PSScriptRoot 'sample\generate.ps1') -Acad $Acad -Dest (Join-Path $buildDir 'sample')
        $practice=Read-CADTransPractice -Drawing $SampleDWG
        if(!$practice) { throw '练习图和生成记录不一致，已停止打包。' }
    }
    $sampleFolder=[IO.Directory]::CreateDirectory((Join-Path $source 'installer\sample')).FullName
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'sample\terms.tsv') -Destination $sampleFolder
    $demo='package main'+[Environment]::NewLine+'func init(){exampleEncoded="'+$practice+'"}'
    [IO.File]::WriteAllText((Join-Path $source 'practice_generated.go'),$demo,[Text.UTF8Encoding]::new($false))
    if(!$Native2024Only) {
        if(!$SdkPackageCache){ $SdkPackageCache=Join-Path $parent 'tools\refs' }
        & (Join-Path $root 'bridge\variants.ps1') -PackageCache $SdkPackageCache -GeneratedSource (Join-Path $source 'sdk_generated.go')
    }
    & $WinRes make --arch amd64 --in (Join-Path $PSScriptRoot 'resources.json') --file-version "$version.0" --product-version "$version.0" --out (Join-Path $source 'rsrc')
    if($LASTEXITCODE -ne 0){throw '生成文件版本和图标失败'}
    & (Join-Path $root 'bridge\build.ps1') -Acad $Acad -Dest $package
    & (Join-Path $root 'desktop\build.ps1') -Dest $package -Intermediate (Join-Path $buildDir 'windows') -Compiler $DesktopCompiler -PackageCache $WebView2Cache
    $desktopHash=(Get-FileHash -LiteralPath (Join-Path $package 'CADTrans.Desktop.dll') -Algorithm SHA256).Hash
    $loaderHash=(Get-FileHash -LiteralPath (Join-Path $package 'WebView2Loader.dll') -Algorithm SHA256).Hash
    $dll=Join-Path $package 'CADTrans.Tables.dll'
    $hash=(Get-FileHash -LiteralPath $dll -Algorithm SHA256).Hash
    $exe=Join-Path $package 'CADTrans.exe'
    Push-Location -LiteralPath $source
    try {
        & go build -buildvcs=false -trimpath -ldflags "-H=windowsgui -s -w -X main.tableBuildHash=$hash -X main.desktopBuildHash=$desktopHash -X main.loaderBuildHash=$loaderHash" -o $exe .
        if($LASTEXITCODE -ne 0){throw '编译图纸翻译程序失败'}
    } finally { Pop-Location }
    $meta=(Get-Item -LiteralPath $exe).VersionInfo
    if ($meta.FileVersion -ne "$version.0" -or $meta.FileDescription -notlike 'CADTrans*') {throw "版本资源不正确 $($meta.FileVersion)"}
    $pe=[IO.File]::ReadAllBytes($exe)
    if([BitConverter]::ToUInt16($pe,([BitConverter]::ToInt32($pe,60)+92)) -ne 2){throw '安装版必须为 Windows GUI 子系统'}
    $actual=& $exe --version | Out-String
    $actual=$actual.Trim()
    if ($actual -ne "CADTrans v$version"){throw '实际程序版本与安装包不一致'}
    [IO.File]::WriteAllText((Join-Path $package 'CADTrans.install'),"CADTrans $version",[Text.UTF8Encoding]::new($false))
    & $ISCC /Q "/DVersion=$version" "/DPackage=$package" "/O$output" (Join-Path $PSScriptRoot 'CADTrans.iss')
    if($LASTEXITCODE -ne 0){throw 'Setup 编译失败'}
    $setup=Join-Path $output "CADTrans-Setup-$version-x64.exe"
    [pscustomobject]@{Version=$version;Setup=$setup;Package=$package;SHA256=(Get-FileHash -LiteralPath $setup -Algorithm SHA256).Hash;Bytes=(Get-Item -LiteralPath $setup).Length}
} finally { Pop-Location }

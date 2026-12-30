[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Dest,
    [Parameter(Mandatory)][string]$Intermediate,
    [string]$Compiler,
    [string]$PackageCache
)
$ErrorActionPreference='Stop'
$tools=Join-Path (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent) 'tools'
if(!$Compiler){$Compiler=Join-Path $tools 'llvm-mingw-20261215-ucrt-x86_64\bin\clang++.exe'}
if(!$PackageCache){$PackageCache=Join-Path $tools 'wv2'}
$Compiler=(Resolve-Path -LiteralPath $Compiler).Path
$Intermediate=[IO.Directory]::CreateDirectory($Intermediate).FullName
$Dest=[IO.Directory]::CreateDirectory($Dest).FullName
$PackageCache=[IO.Directory]::CreateDirectory($PackageCache).FullName
$version='1.0.4402.50'
$sha='CE932A5FC2E49A050839434EEC3D31F8FF0B7CB8E2FFCC79CB541B256F4B1F2B'
$file="microsoft.web.webview2.$version.nupkg"
$package=Join-Path $PackageCache $file
if(!(Test-Path -LiteralPath $package -PathType Leaf)){
    $part=Join-Path $Intermediate "$file.download"
    Invoke-WebRequest -Uri "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/$version/$file" -OutFile $part -UseBasicParsing
    if((Get-FileHash -LiteralPath $part -Algorithm SHA256).Hash -ne $sha){throw 'WebView2 SDK 下载校验失败'}
    Copy-Item -LiteralPath $part -Destination $package
}
if((Get-FileHash -LiteralPath $package -Algorithm SHA256).Hash -ne $sha){throw 'WebView2 SDK 版本或校验值不匹配'}
Add-Type -AssemblyName System.IO.Compression.FileSystem
$files=@{
    'build/native/include/WebView2.h' = Join-Path $Intermediate 'WebView2.h'
    'runtimes/win-x64/native/WebView2Loader.dll' = Join-Path $Dest 'WebView2Loader.dll'
    'LICENSE.txt' = Join-Path $Dest 'WebView2-LICENSE.txt'
}
$zip=[IO.Compression.ZipFile]::OpenRead($package)
try {
    foreach($name in $files.Keys) {
        [IO.Compression.ZipFileExtensions]::ExtractToFile($zip.GetEntry($name),$files[$name],$true)
    }
} finally { $zip.Dispose() }
$flags=@(
    '-std=c++17','-fms-extensions','-municode','-DUNICODE','-D_UNICODE','-D_WIN32_WINNT=0x0A00',
    '-O2','-static','-shared','-Wl,--no-insert-timestamp','-s','-Wall','-Wextra','-Wno-missing-field-initializers',
    '-I',$Intermediate,(Join-Path $PSScriptRoot 'window.cpp'),'-o',(Join-Path $Dest 'CADTrans.Desktop.dll'),
    '-luser32','-lshell32','-lole32','-luuid','-lgdi32','-ldwmapi'
)
& $Compiler @flags
if($LASTEXITCODE -ne 0){ throw '编译原生桌面窗口失败' }

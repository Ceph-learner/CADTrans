param(
 [string]$Acad = "C:\Program Files\Autodesk\AutoCAD 2024",
 [Parameter(Mandatory=$true)][string]$Dest
)
$ErrorActionPreference='Stop'
$csc=Join-Path $env:windir 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
$ac=Join-Path $Acad 'accoremgd.dll'
$db=Join-Path $Acad 'acdbmgd.dll'
foreach($file in @($ac,$db,$csc)){ if (!(Test-Path -LiteralPath $file)) { throw "找不到编译依赖 $file"} }
[IO.Directory]::CreateDirectory($Dest) | Out-Null
$dll=Join-Path $Dest 'CADTrans.Tables.dll'
& $csc /nologo /target:library /platform:x64 /optimize+ /codepage:65001 "/r:$ac" "/r:$db" "/out:$dll" (Join-Path $PSScriptRoot 'TableBridge.cs') (Join-Path $PSScriptRoot 'Clearance.cs')
if ($LASTEXITCODE -ne 0) {throw '表格组件构建失败'}

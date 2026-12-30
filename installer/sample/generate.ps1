param(
    [string]$Acad = 'C:\Program Files\Autodesk\AutoCAD 2024',
    [Parameter(Mandatory=$true)][string]$Dest,
    [string]$Template
)
$ErrorActionPreference='Stop'
$Dest=[IO.Directory]::CreateDirectory($Dest).FullName
$csc=Join-Path $env:windir 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
$cadExe=Join-Path $Acad 'accoreconsole.exe'
if(!$Template){
    $match=Get-ChildItem -Path (Join-Path $env:LOCALAPPDATA 'Autodesk\AutoCAD 2024\R*\*\Template\acadiso.dwt') -File | Select-Object -First 1
    $Template=$match.FullName
}
if(!$Template -or !(Test-Path -LiteralPath $Template -PathType Leaf)){ throw '请指定 AutoCAD 的 acadiso.dwt 空白模板' }
$assembly=Join-Path $Dest 'DemoMaker.dll'
$target=Join-Path $Dest 'practice.dwg'
if(Test-Path -LiteralPath $target){throw '样图生成目录已有同名文件，请另选空目录'}
& $csc /nologo /target:library /platform:x64 /optimize+ /codepage:65001 "/r:$Acad\accoremgd.dll" "/r:$Acad\acdbmgd.dll" "/out:$assembly" (Join-Path $PSScriptRoot 'MakeSample.cs')
if($LASTEXITCODE -ne 0){throw '样图工具编译失败'}
Copy-Item -LiteralPath $Template -Destination (Join-Path $Dest 'seed.dwg')
$script=Join-Path $Dest 'make.scr'
$lines=@('(setvar "CMDECHO" 0)','(command "_.NETLOAD" (strcat (getvar "DWGPREFIX") "DemoMaker.dll"))','CADTRANS_MAKE_SAMPLE','_.QUIT','_Y','')
[IO.File]::WriteAllLines($script,$lines,[Text.Encoding]::ASCII)
$proc=[Diagnostics.ProcessStartInfo]::new()
$proc.FileName=$cadExe
$proc.WorkingDirectory=$Dest
$proc.Arguments='/i "'+(Join-Path $Dest 'seed.dwg')+'" /s "'+$script+'" /isolate CADTransMakeSample "'+(Join-Path $Dest 'profile')+'"'
$proc.EnvironmentVariables['CADTRANS_SAMPLE_DIR']=$Dest
$proc.EnvironmentVariables['USERNAME']='CADTrans'
$proc.UseShellExecute=$false
$proc.CreateNoWindow=$true
$proc.RedirectStandardOutput=$true
$proc.StandardOutputEncoding=[Text.Encoding]::Unicode
$child=[Diagnostics.Process]::Start($proc)
$log=$child.StandardOutput.ReadToEndAsync()
if(!$child.WaitForExit(90000)){$child.Kill();throw '构造样图超时'}
[IO.File]::WriteAllText((Join-Path $Dest 'sample.log'),$log.Result)
if($child.ExitCode -ne 0 -or !(Test-Path -LiteralPath $target)){throw "样图未生成，请检查 $Dest"}
. (Join-Path $PSScriptRoot 'cache.ps1')
Write-CADTransPracticeRecord -Drawing $target
$target

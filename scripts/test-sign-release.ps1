#requires -Version 7.0
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
$root=Join-Path $project ('testdata/signing-negative-'+[guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root)|Out-Null
$fixtureInput=Join-Path $root 'fixture.exe';[IO.File]::WriteAllText($fixtureInput,'synthetic input, never executed')
$original=(Get-FileHash $fixtureInput).Hash
$checks=@()
foreach($case in @('missing-certificate','invalid-thumbprint','existing-output','http-timestamp')){
 $out=Join-Path $root $case;$thumb='0000000000000000000000000000000000000000';$url='https://timestamp.invalid'
 if($case -eq 'invalid-thumbprint'){$thumb='invalid'}
 if($case -eq 'existing-output'){[IO.Directory]::CreateDirectory($out)|Out-Null}
 if($case -eq 'http-timestamp'){$url='http://timestamp.invalid'}
 $refused=$false
 try{& (Join-Path $PSScriptRoot 'sign-release.ps1') -InputFiles $fixtureInput -OutputDirectory $out -CertificateThumbprint $thumb -TimestampServer $url}catch{$refused=$true}
 if(!$refused -or (Get-FileHash $fixtureInput).Hash -ne $original -or (Test-Path (Join-Path $out 'SIGNING.json'))){throw 'Signing refusal test failed'}
 if($case -ne 'existing-output' -and (Test-Path $out)){throw 'Refusal created output'}
 $checks+=$case
}
@{status='PASS';checks=$checks;realCertificateSigningTested=$false}|ConvertTo-Json -Depth 4|Set-Content (Join-Path $root 'results.json')
Write-Output ('Signing refusal checks PASS: '+$root)

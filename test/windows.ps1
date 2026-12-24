# End-to-end test. It installs Shh on this machine, checks it, breaks it on
# purpose, and removes it again. Meant for a throwaway machine such as CI.
$ErrorActionPreference = 'Stop'
$setup = (Get-ChildItem "$PSScriptRoot/../dist/Shh-Setup-*.exe" | Where-Object Name -NotLike '*arm64*' | Select-Object -First 1).FullName
$log = "$env:ProgramFiles\Shh\data\shh.log"
$ad = 'ad.doubleclick.net'
$script:failed = 0

function Check($what, [scriptblock]$test) {
  $ok = $false; $why = ''
  for ($i = 0; $i -lt 20 -and -not $ok; $i++) {
    try { $ok = [bool](& $test) } catch { $why = $_.Exception.Message }
    if (-not $ok) { Start-Sleep -Milliseconds 700 }
  }
  if ($ok) { Write-Host "PASS  $what" } else { Write-Host "FAIL  $what  $why"; $script:failed++ }
}
function Run($exe, $argList) {
  $p = Start-Process $exe $argList -Wait -PassThru -RedirectStandardError err.txt
  if ($p.ExitCode -ne 0) { Write-Host (Get-Content err.txt -Raw) }
  $p.ExitCode
}
function Dns4 { (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Select-Object -First 1 | Get-DnsClientServerAddress -AddressFamily IPv4).ServerAddresses -join ',' }
function Addr($name) { (Resolve-DnsName $name -Type A -DnsOnly | Where-Object Type -eq A | Select-Object -First 1).IPAddress }
function Post($path, $body) { Invoke-RestMethod "http://127.0.0.1:7447/api/$path" -Method Post -Headers @{'X-Shh' = '1' } -Body ($body | ConvertTo-Json) | Out-Null }
function Status { Invoke-RestMethod http://127.0.0.1:7447/api/status }
function Page($url) {
  $chromeArgs = '--headless=new', '--disable-gpu', '--no-first-run', '--enable-logging=stderr', "--user-data-dir=$env:TEMP\shh-chrome-$(Get-Random)", '--dump-dom', $url
  $p = Start-Process "$env:ProgramFiles\Google\Chrome\Application\chrome.exe" $chromeArgs -PassThru -RedirectStandardOutput page.txt -RedirectStandardError page-err.txt
  if (-not $p.WaitForExit(20000)) { $p.Kill($true) }
  $script:page = (Get-Content page.txt -Raw) + (Get-Content page-err.txt -Raw)
  $script:page
}

$before = Dns4
Write-Host "DNS before: $before"
Check 'ad domain resolves before install' { (Addr $ad) -notin $null, '0.0.0.0' }

Check 'Chrome works before install' { (Page 'https://github.com') -match '<title>.*GitHub' }

Check 'installer succeeds' { (Run $setup 'install --quiet') -eq 0 }
if ($script:failed) { Get-Content $log -ErrorAction SilentlyContinue; exit 1 }
Check 'YouTube add-on is in place' {
  $dir = (Status).addonDir
  (Get-Content "$dir\manifest.json" -Raw | ConvertFrom-Json).version -eq (Status).version -and (Test-Path "$dir\player.js")
}
Check 'adapter now uses Shh' { (Dns4) -eq '127.0.0.1' }
Check 'ad domain is blocked system-wide' { (Addr $ad) -eq '0.0.0.0' }
Check 'normal site resolves' { (Addr 'github.com') -notin $null, '0.0.0.0' }
Check 'normal site loads' { (Invoke-WebRequest https://github.com -UseBasicParsing).StatusCode -eq 200 }
Check 'Chrome loads a normal site' { (Page 'https://github.com') -match '<title>.*GitHub' }
Check 'Chrome cannot reach the ad domain' { (Page "https://$ad/") -match 'ERR_(ADDRESS|CONNECTION|NAME)' }
if ($script:failed) { Write-Host '--- last Chrome output'; $script:page.Substring(0, [Math]::Min(3000, $script:page.Length)) }
Check 'full lists were downloaded' { $s = Status; $s.listsUpdated -and $s.rules -gt 150000 }
Check 'every connection is protected' { $a = (Status).adapters; $a.Count -gt 0 -and -not ($a | Where-Object { -not $_.protected }) }

Post enabled @{ enabled = $false; minutes = 5 }
Check 'pause lets ads through' { (Addr $ad) -ne '0.0.0.0' }
Post enabled @{ enabled = $true }
Check 'resume blocks again' { (Addr $ad) -eq '0.0.0.0' }
Post rule @{ domain = $ad; action = 'allow' }
Check 'allow rule works' { (Addr $ad) -ne '0.0.0.0' }

$idx = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Select-Object -First 1).InterfaceIndex
Set-DnsClientServerAddress -InterfaceIndex $idx -ResetServerAddresses
Check 'takes DNS back after something resets it' { (Dns4) -eq '127.0.0.1' }

Stop-Process -Id (Get-CimInstance Win32_Service -Filter "Name='Shh'").ProcessId -Force
Check 'comes back after a crash' { (Get-Service Shh).Status -eq 'Running' -and (Addr 'github.com') }

Stop-Service Shh
Check 'stopping gives the original DNS back' { (Dns4) -eq $before }
Check 'internet works while stopped' { (Addr 'github.com') -notin $null, '0.0.0.0' }

Check 'installing over the old copy works' { (Run $setup 'install --quiet') -eq 0 }
Check 'rules survive an update' { (Status).allow -contains $ad }
Write-Host '--- service log'; Get-Content $log

Check 'uninstaller succeeds' { (Run "$env:ProgramFiles\Shh\shh.exe" 'uninstall --quiet') -eq 0 }
Check 'original DNS is back' { (Dns4) -eq $before }
Check 'service is gone' { -not (Get-Service Shh -ErrorAction SilentlyContinue) }
Check 'files are gone' { -not (Test-Path "$env:ProgramFiles\Shh") }
Check 'internet works after uninstall' { (Invoke-WebRequest https://github.com -UseBasicParsing).StatusCode -eq 200 }

# A user's own DNS servers must come back too, and a taken port must be refused.
Set-DnsClientServerAddress -InterfaceIndex $idx -ServerAddresses 8.8.8.8, 1.1.1.1
Check 'installs over custom DNS' { (Run $setup 'install --quiet') -eq 0 -and (Dns4) -eq '127.0.0.1' }
Check 'uninstalls again' { (Run $setup 'uninstall --quiet') -eq 0 }
Check 'custom DNS servers are restored in order' { (Dns4) -eq '8.8.8.8,1.1.1.1' }
$busy = [Net.Sockets.UdpClient]::new([Net.IPEndPoint]::new([Net.IPAddress]::Loopback, 53))
$code = Run $setup 'install --quiet'
Check 'refuses to install when the DNS port is taken' { $code -ne 0 }
Check 'and leaves DNS alone' { (Dns4) -eq '8.8.8.8,1.1.1.1' }
$busy.Close()

if ($script:failed) { Write-Host "$script:failed checks failed"; exit 1 }
Write-Host 'All checks passed'

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$id = 'momus-dev-' + [guid]::NewGuid().ToString('N').Substring(0, 12)

function ConvertTo-QuotedArg([string]$s) {
    if ($s -ne '' -and $s -notmatch '[\s"]') { return $s }
    '"' + (($s -replace '(\\*)"', '$1$1\"') -replace '(\\+)$', '$1$1') + '"'
}

function Invoke-Quiet([string]$exe, [string[]]$argv, [hashtable]$vars = @{}) {
    $i = New-Object Diagnostics.ProcessStartInfo
    $i.FileName = (Get-Command $exe -CommandType Application | Select-Object -First 1).Path
    $i.Arguments = ($argv | ForEach-Object { ConvertTo-QuotedArg $_ }) -join ' '
    $i.UseShellExecute = $false
    $i.CreateNoWindow = $true
    $i.RedirectStandardOutput = $true
    $i.RedirectStandardError = $true
    foreach ($k in $vars.Keys) { $i.EnvironmentVariables[$k] = $vars[$k] }
    $p = [Diagnostics.Process]::Start($i)
    $out = $p.StandardOutput.ReadToEndAsync()
    $err = $p.StandardError.ReadToEndAsync()
    $p.WaitForExit()
    @{ Code = $p.ExitCode; Out = $out.Result.Trim(); Err = $err.Result.Trim() }
}

function Invoke-Checked([string]$exe, [string[]]$argv, [hashtable]$vars = @{}) {
    $r = Invoke-Quiet $exe $argv $vars
    if ($r.Code -ne 0) { throw "$exe $($argv[0]) failed: $($r.Err)" }
    $r.Out
}

function Assert-Tool([string]$name) {
    if (-not (Get-Command $name -CommandType Application -ErrorAction SilentlyContinue)) {
        throw "$name is not installed or not in PATH"
    }
}

function Get-DockerArch {
    Assert-Tool docker
    $r = Invoke-Quiet docker @('version', '--format', '{{.Server.Os}}/{{.Server.Arch}}')
    if ($r.Code -ne 0) { throw 'Docker is not running or cannot be reached; start Docker Desktop and try again' }
    $os, $arch = $r.Out -split '/'
    if ($os -ne 'linux') { throw 'Docker runs Windows containers; switch Docker Desktop to Linux containers' }
    $arch
}

function Get-NumberText($value, $tokens) {
    $same = $tokens | Where-Object { $_.Kind -eq 'Number' -and $_.Value -eq $value -and $_.Value.GetType() -eq $value.GetType() }
    $typed = @($same | ForEach-Object { $_.Text } | Select-Object -Unique)
    if ($typed.Count -gt 1) { throw "PowerShell reads $($typed -join ' and ') as the same number; put them in quotes" }
    if ($typed) { $typed[0] } else { [string]$value }
}

function ConvertTo-Text($list, [string]$line) {
    $tokens = $null
    $null = [Management.Automation.Language.Parser]::ParseInput($line, [ref]$tokens, [ref]$null)
    $out = New-Object Collections.Generic.List[string]
    $join = $false
    foreach ($a in $list) {
        $text = @($a | ForEach-Object { if ($_ -is [ValueType]) { Get-NumberText $_ $tokens } else { [string]$_ } }) -join ','
        if ($join -or ($out.Count -and $out[$out.Count - 1] -like '-*=*' -and $text -like '.*')) {
            $out[$out.Count - 1] += $text
        } else {
            $out.Add($text)
        }
        $join = $text -like '-*=*:' -and $line -notmatch ([regex]::Escape($text) + '(\s|$)')
    }
    , $out.ToArray()
}

function Get-RawArgument {
    $all = [Environment]::GetCommandLineArgs()
    for ($n = 1; $n -lt $all.Count; $n++) {
        if ($all[$n] -like '*dev.ps1') { return , @($all | Select-Object -Skip ($n + 1)) }
    }
    throw 'could not read the command line'
}

function Get-EnvName([string[]]$argv) {
    for ($n = 0; $n -lt $argv.Count; $n++) {
        $name = ''
        if ($argv[$n] -match '^--?e=([^=]+)$') { $name = $Matches[1] }
        elseif ($n -gt 0 -and $argv[$n - 1] -match '^--?e$') { $name = $argv[$n] }
        if ($name -eq '' -or $name.Contains('=')) { continue }
        if ($name -eq 'DOCKER_HOST') { throw '-e DOCKER_HOST would redirect momus itself; write -e DOCKER_HOST=VALUE' }
        if (-not (Test-Path -LiteralPath "env:$name")) { throw "-e ${name}: not set in your shell" }
        $name
    }
}

function Invoke-Momus([string[]]$argv) {
    $names = @(Get-EnvName $argv)
    Assert-Tool go
    $arch = Get-DockerArch
    $tmp = Join-Path ([IO.Path]::GetTempPath()) $id
    $image = "${id}:tmp"
    try {
        $null = New-Item -ItemType Directory $tmp
        $null = Invoke-Checked go @('-C', $root, 'build', '-o', "$tmp\momus", '.') @{ GOOS = 'linux'; GOARCH = $arch; CGO_ENABLED = '0' }
        [IO.File]::WriteAllBytes("$tmp\empty.tar", (New-Object byte[] 1024))
        $null = Invoke-Checked docker @('import', "$tmp\empty.tar", $image)
        $create = @('create', '--name', $id, '--network=none', '--pid=host', '--cgroupns=host', '--cap-add=SYS_PTRACE',
            '-v', '/var/run/docker.sock:/var/run/docker.sock')
        foreach ($n in $names) { $create += '-e', $n }
        $null = Invoke-Checked docker ($create + $image + '/momus' + $argv)
        $null = Invoke-Checked docker @('cp', "$tmp\momus", "${id}:/momus")
        & docker start --attach $id
        $script:code = $LASTEXITCODE
    } finally {
        $null = Invoke-Quiet docker @('stop', '-t', '90', $id)
        $null = Invoke-Quiet docker @('rm', '-f', '-v', $id)
        $null = Invoke-Quiet docker @('rmi', $image)
        Remove-Item -Recurse -Force -LiteralPath $tmp -ErrorAction SilentlyContinue
    }
}

function Invoke-Test {
    Assert-Tool go
    & go -C $root vet -tags e2e ./...
    $script:code = $LASTEXITCODE
    if ($script:code -ne 0) { return }
    & go -C $root test ./...
    $script:code = $LASTEXITCODE
}

function Invoke-E2E {
    $null = Get-DockerArch
    $mod = Get-Content -Raw (Join-Path $root 'go.mod')
    if ($mod -notmatch '(?m)^toolchain go(\S+)' -and $mod -notmatch '(?m)^go (\S+)') { throw 'go.mod names no Go version' }
    $goImage = "golang:$($Matches[1])-alpine"
    $dockerImage = 'docker:29-dind'
    $pulled = @()
    $sh = @'
apk add --quiet procps || exit 2
dockerd-entrypoint.sh dockerd >/tmp/dockerd.log 2>&1 &
n=0
until docker version >/dev/null 2>&1; do
  n=$((n+1))
  if [ $n -gt 60 ]; then tail -n 20 /tmp/dockerd.log; echo 'the inner Docker did not start'; exit 2; fi
  sleep 1
done
cd /src && go test -tags e2e -count=1 ./e2e
'@ -replace "`r", ''
    try {
        foreach ($i in $goImage, $dockerImage) {
            if ((Invoke-Quiet docker @('image', 'inspect', $i)).Code -eq 0) { continue }
            $pulled += $i
            foreach ($try in 1..3) {
                & docker pull $i
                if ($LASTEXITCODE -eq 0) { break }
            }
            if ($LASTEXITCODE -ne 0) { throw "could not pull $i" }
        }
        $null = Invoke-Checked docker @('create', '--name', "$id-go", '-v', '/usr/local/go', $goImage)
        $null = Invoke-Checked docker @('create', '--name', $id, '--privileged', '--volumes-from', "$id-go",
            '--mount', "type=bind,source=$root,target=/src,readonly", '-e', 'DOCKER_TLS_CERTDIR=',
            '-e', 'DOCKER_HOST=unix:///var/run/docker.sock', '-e', 'GOFLAGS=-buildvcs=false',
            '-e', 'PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/usr/local/go/bin',
            '--entrypoint', 'sh', $dockerImage, '-c', $sh)
        & docker start --attach $id
        $script:code = $LASTEXITCODE
    } finally {
        $null = Invoke-Quiet docker @('rm', '-f', '-v', $id, "$id-go")
        foreach ($i in $pulled) { $null = Invoke-Quiet docker @('rmi', $i) }
    }
}

$code = 2
$finished = $false
try {
    if ($MyInvocation.Line) { $argv = ConvertTo-Text $args $MyInvocation.Line } else { $argv = Get-RawArgument }
    $command, $rest = $argv
    $rest = @($rest | Where-Object { $null -ne $_ })
    $PSNativeCommandUseErrorActionPreference = $false
    $ErrorActionPreference = 'Continue'
    if ($command -eq 'run') { Invoke-Momus $rest }
    elseif ($command -eq 'test' -and -not $rest) { Invoke-Test }
    elseif ($command -eq 'e2e' -and -not $rest) { Invoke-E2E }
    else { throw 'usage: scripts/dev.ps1 test | run [momus flags] OLD NEW | e2e' }
    $finished = $true
} catch {
    [Console]::Error.WriteLine("dev.ps1: $($_.Exception.Message)")
    $code = 2
    $finished = $true
} finally {
    if (-not $finished -and -not $MyInvocation.Line) { $Host.SetShouldExit(130) }
}
exit $code

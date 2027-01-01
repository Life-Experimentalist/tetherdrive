# Installs or updates Tetherdrive for the current user.
#
#   irm https://tetherdrive.vkrishna04.me/install.ps1 | iex
#
# Build it on your own PC from the source instead (needs Go):
#
#   & ([scriptblock]::Create((irm https://tetherdrive.vkrishna04.me/install.ps1))) -FromSource
#
# Remove it again (your settings are kept):
#
#   & ([scriptblock]::Create((irm https://tetherdrive.vkrishna04.me/install.ps1))) -Uninstall
#
# There is one install folder, so an update replaces the copy you have.
param(
    [switch]$FromSource,   # build with Go rather than download the release
    [switch]$NoStart,
    [switch]$Uninstall,    # remove the program and what the install set up
    [string]$Dir = (Join-Path $env:LOCALAPPDATA 'Programs\Tetherdrive')
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

# Asks the running copy to quit, which takes its drives away cleanly.
function Stop-Tetherdrive($exe) {
    $running = Get-Process tetherdrive -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }
    if ($running) {
        Write-Host 'Closing the running copy. Its drives go away until the new one starts.'
        Add-Type -Namespace Tetherdrive -Name Window -MemberDefinition @'
[DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern System.IntPtr FindWindowW(string c, string t);
[DllImport("user32.dll")] public static extern bool PostMessageW(System.IntPtr h, uint m, System.IntPtr w, System.IntPtr l);
'@
        $window = [Tetherdrive.Window]::FindWindowW('Tetherdrive', 'Local\Tetherdrive')
        if ($window -ne [IntPtr]::Zero) { [void][Tetherdrive.Window]::PostMessageW($window, 0x10, [IntPtr]::Zero, [IntPtr]::Zero) }
        foreach ($p in $running) {
            if (-not $p.WaitForExit(30000)) { throw 'Tetherdrive is still running. Quit it from the tray icon and run this again.' }
        }
    }
}

# WinFsp keeps this for the whole PC. With it, a drive is a real disk to every
# program, also one run as administrator. Changing it needs permission once.
function Get-WinFsp { Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\WinFsp' -ErrorAction SilentlyContinue }

# Runs reg.exe once per line as administrator, behind one permission prompt.
# Both programs are named by their full path, and /d keeps cmd from running the
# user's own start-up command. PowerShell is not used here: a user can make it
# load their code.
function Edit-WinFspAsAdmin([string[]]$changes) {
    $system = [Environment]::SystemDirectory
    $key = 'HKLM\SOFTWARE\WOW6432Node\WinFsp'
    $commands = $changes | ForEach-Object { $verb, $rest = $_ -split ' ', 2; "`"$system\reg.exe`" $verb $key $rest /f /reg:64" }
    try { Start-Process "$system\cmd.exe" -Verb RunAs -WindowStyle Hidden -Wait -ArgumentList "/d /s /c `"$($commands -join ' && ')`"" }
    catch { Write-Warning 'permission was not given' }
}

function Enable-WholeDisks {
    if ((Get-WinFsp).MountUseMountmgrFromFSD -eq 1) { return }
    Write-Host 'Letting the drives show to every program (Windows will ask for permission)'
    # The second value records that this script set the first, for -Uninstall.
    Edit-WinFspAsAdmin 'add /v MountUseMountmgrFromFSD /t REG_DWORD /d 1', 'add /v SetByTetherdrive /t REG_DWORD /d 1'
}

function Uninstall-Tetherdrive {
    $exe = Join-Path $Dir 'tetherdrive.exe'
    Stop-Tetherdrive $exe
    $key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
    $auto = (Get-ItemProperty $key -ErrorAction SilentlyContinue).Tetherdrive
    if ($auto -and $auto.Trim('"') -eq $exe) { Remove-ItemProperty $key -Name Tetherdrive }
    Remove-Item $exe -Force -ErrorAction SilentlyContinue
    # Names and icons of drives that a killed copy left behind.
    $ours = "$env:LOCALAPPDATA\Tetherdrive\icons\*"
    Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\DriveIcons' -ErrorAction SilentlyContinue | ForEach-Object {
        $icon = (Get-ItemProperty "$($_.PSPath)\DefaultIcon" -ErrorAction SilentlyContinue).'(default)'
        if ($icon -like $ours) { Remove-Item "$($_.PSPath)\DefaultIcon", "$($_.PSPath)\DefaultLabel" -ErrorAction SilentlyContinue }
    }
    Remove-Item "$env:LOCALAPPDATA\Tetherdrive\icons" -Recurse -Force -ErrorAction SilentlyContinue
    if ((Test-Path $Dir) -and -not (Get-ChildItem $Dir -Force)) { Remove-Item $Dir }
    if ((Get-WinFsp).SetByTetherdrive -eq 1) {
        Write-Host 'Taking back the WinFsp setting (Windows will ask for permission)'
        Edit-WinFspAsAdmin 'delete /v MountUseMountmgrFromFSD', 'delete /v SetByTetherdrive'
    }
    Write-Host "Tetherdrive is removed. Your settings are still in $env:APPDATA\Tetherdrive"
}

# A script run through iex must not call exit: that would close the window.
function Install-Tetherdrive {
    $repo = 'Life-Experimentalist/tetherdrive'
    $exe = Join-Path $Dir 'tetherdrive.exe'
    $new = Join-Path $Dir 'tetherdrive.new.exe'
    New-Item -ItemType Directory -Force $Dir | Out-Null

    foreach ($p in @(@('WinFsp.WinFsp', "${env:ProgramFiles(x86)}\WinFsp"), @('SSHFS-Win.SSHFS-Win', "$env:ProgramFiles\SSHFS-Win"))) {
        if (-not (Test-Path $p[1])) {
            Write-Host "Installing $($p[0]) (Windows will ask for permission)"
            winget install --exact --id $p[0]
            if ($LASTEXITCODE -ne 0) { throw "winget could not install $($p[0])" }
        }
    }

    Enable-WholeDisks

    if ($FromSource) {
        if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw 'Go is not installed: winget install GoLang.Go' }
        $work = Join-Path $Dir 'build'
        $before = $env:GOBIN
        try {
            # Go checks what it downloads against its public checksum database.
            $env:GOBIN = $work
            go install -trimpath -ldflags '-H windowsgui -s -w' "github.com/$repo@latest"
            if ($LASTEXITCODE -ne 0) { throw 'the build failed' }
            Move-Item (Join-Path $work 'tetherdrive.exe') $new -Force
        } finally {
            $env:GOBIN = $before
            Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
        }
    } else {
        $release = Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest" -Headers @{ 'User-Agent' = 'tetherdrive-install' }
        $asset = $release.assets | Where-Object name -eq 'tetherdrive.exe'
        if (-not $asset.digest) { throw "release $($release.tag_name) has no checksum to check the download against" }
        Write-Host "Downloading Tetherdrive $($release.tag_name)"
        Invoke-WebRequest $asset.browser_download_url -OutFile $new -UseBasicParsing
        $got = 'sha256:' + (Get-FileHash $new -Algorithm SHA256).Hash.ToLower()
        if ($got -ne $asset.digest) {
            Remove-Item $new
            throw 'the download does not match the checksum of the release, so it was deleted'
        }
    }

    Stop-Tetherdrive $exe
    for ($try = 1; ; $try++) {
        try { Move-Item $new $exe -Force; break }
        catch { if ($try -ge 5) { throw "could not replace $exe. Close every program that runs it (an AI agent may run 'tetherdrive mcp') and try again." }; Start-Sleep 2 }
    }

    # Another copy somewhere else is how versions drift apart.
    Get-Process tetherdrive -ErrorAction SilentlyContinue | Where-Object { $_.Path -and $_.Path -ne $exe } |
        ForEach-Object { Write-Warning "another copy is running from $($_.Path). Quit it and delete it." }

    # Start with Windows follows the copy that was just installed.
    $key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
    $auto = (Get-ItemProperty $key -ErrorAction SilentlyContinue).Tetherdrive
    if ($auto -and $Dir -eq (Join-Path $env:LOCALAPPDATA 'Programs\Tetherdrive') -and $auto.Trim('"') -ne $exe) {
        Set-ItemProperty $key -Name Tetherdrive -Value "`"$exe`""
        Write-Host "Start with Windows now points at $exe"
    }

    # Through Explorer, so it does not end when this window closes.
    if (-not $NoStart) { Start-Process explorer.exe -ArgumentList "`"$exe`"" }
    Write-Host "Tetherdrive is in $exe"
}

if ($Uninstall) { Uninstall-Tetherdrive } else { Install-Tetherdrive }

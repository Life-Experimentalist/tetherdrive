# Installs or updates Tetherdrive for the current user.
#
#   irm https://tetherdrive.vkrishna04.me/install.ps1 | iex
#
# Build it on your own PC from the source instead (needs Go):
#
#   & ([scriptblock]::Create((irm https://tetherdrive.vkrishna04.me/install.ps1))) -FromSource
#
# There is one install folder, so an update replaces the copy you have.
param(
    [switch]$FromSource,   # build with Go rather than download the release
    [switch]$NoStart,
    [string]$Dir = (Join-Path $env:LOCALAPPDATA 'Programs\Tetherdrive')
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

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

Install-Tetherdrive

# RemoteAgent host installer for Windows PowerShell 5.1 and PowerShell 7.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    if ($env:OS -ne 'Windows_NT' -or -not [Environment]::Is64BitOperatingSystem) {
        throw 'RemoteAgent requires 64-bit Windows.'
    }
    if ((Get-Location).Provider.Name -ne 'FileSystem') {
        throw 'Open a writable folder first.'
    }

    $folder = (Get-Location).ProviderPath
    $target = Join-Path $folder 'ra-bin'
    if (Test-Path -LiteralPath $target) {
        throw 'ra-bin already exists. Open an empty folder or start your existing installation with .\ra-bin\ra-host.exe serve'
    }

    $id = [Guid]::NewGuid().ToString('N')
    $archive = Join-Path $folder "ra-$id.zip"
    $stage = Join-Path $folder "ra-$id"
    $primary = 'https://ra.cocoseek.xyz/dl/win.zip'
    $backup = 'https://github.com/1222hxy/remoteagent/releases/latest/download/ra-host-windows-amd64.zip'

    Write-Host "Downloading RemoteAgent for Windows x64 to $target"
    try {
        try {
            Invoke-WebRequest -Uri $primary -UseBasicParsing -OutFile $archive
        } catch {
            Write-Warning 'Download failed. Retrying from GitHub Releases.'
            Invoke-WebRequest -Uri $backup -UseBasicParsing -OutFile $archive
        }
        # Avoid loading a PowerShell 7 archive module inside Windows PowerShell.
        Import-Module (Join-Path $PSHOME 'Modules\Microsoft.PowerShell.Archive')
        Expand-Archive -LiteralPath $archive -DestinationPath $stage
        if (-not (Test-Path -LiteralPath (Join-Path $stage 'ra-host.exe') -PathType Leaf)) {
            throw 'The package does not contain ra-host.exe.'
        }
        Rename-Item -LiteralPath $stage -NewName 'ra-bin'
    } finally {
        if (Test-Path -LiteralPath $archive -PathType Leaf) {
            Remove-Item -LiteralPath $archive
        }
        if (Test-Path -LiteralPath $stage -PathType Container) {
            $scratch = Get-Item -LiteralPath $stage -Force
            if ($scratch.FullName -eq $stage -and $scratch.Parent.FullName -eq $folder -and
                -not ($scratch.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                Remove-Item -LiteralPath $scratch.FullName -Recurse -Force
            }
        }
    }

    Write-Host 'Starting ra-host on 127.0.0.1:8942. Press Ctrl+C to stop.'
    & (Join-Path $target 'ra-host.exe') serve --listen 127.0.0.1:8942 --advertise=false
    if ($LASTEXITCODE -ne 0) { throw "ra-host exited with code $LASTEXITCODE." }
}

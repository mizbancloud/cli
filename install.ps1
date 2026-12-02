# MizbanCloud CLI installer for Windows.
#
#   irm https://raw.githubusercontent.com/mizbancloud/cli/main/install.ps1 | iex
#
# Downloads mizban-windows-<arch>.exe from
# https://github.com/mizbancloud/cli/releases, verifies it against the
# release's SHA256SUMS, installs it as %LOCALAPPDATA%\mizban\bin\mizban.exe
# and adds that directory to the user PATH.
#
# Environment variables:
#   MIZBAN_VERSION          release tag to install, e.g. v1.2.0 (default: latest)
#   MIZBAN_INSTALL_DIR      target directory (default: %LOCALAPPDATA%\mizban\bin)
#   MIZBAN_DOWNLOAD_URL     base URL serving the release files (mirrors, tests)
#   MIZBAN_NO_MODIFY_PATH   set to 1 to leave the user PATH unchanged

& {
    $ErrorActionPreference = 'Stop'
    Set-StrictMode -Version 3.0
    $ProgressPreference = 'SilentlyContinue'

    $repo = 'mizbancloud/cli'

    # Windows PowerShell 5.1 may default to TLS 1.0; GitHub requires 1.2+.
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    } catch { }

    $arch = $null
    try { $arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString() } catch { }
    if (-not $arch) {
        $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    }
    switch -Regex ($arch) {
        '^(x64|amd64)$' { $goarch = 'amd64'; break }
        '^arm64$' { $goarch = 'arm64'; break }
        default { throw "mizban install: unsupported architecture: $arch" }
    }

    $name = "mizban-windows-$goarch.exe"
    if ($env:MIZBAN_DOWNLOAD_URL) {
        $base = $env:MIZBAN_DOWNLOAD_URL.TrimEnd('/')
    } elseif ($env:MIZBAN_VERSION) {
        $base = "https://github.com/$repo/releases/download/$($env:MIZBAN_VERSION)"
    } else {
        $base = "https://github.com/$repo/releases/latest/download"
    }

    $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ('mizban-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $download = Join-Path $tmp $name
        $sums = Join-Path $tmp 'SHA256SUMS'

        Write-Host "mizban install: downloading $name from $base"
        Invoke-WebRequest -UseBasicParsing -Uri "$base/$name" -OutFile $download
        Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile $sums

        # Lines look like "<sha256>  <file>" (or "<sha256> *<file>").
        $expected = $null
        foreach ($line in Get-Content -LiteralPath $sums) {
            $parts = $line.Trim() -split '\s+', 2
            if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $name) {
                $expected = $parts[0].ToLowerInvariant()
                break
            }
        }
        if (-not $expected) {
            throw "mizban install: no checksum for $name in SHA256SUMS"
        }
        $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $download).Hash.ToLowerInvariant()
        if ($actual -ne $expected) {
            throw "mizban install: CHECKSUM MISMATCH for ${name}: expected $expected, got $actual. The download is corrupt or was tampered with; nothing was installed."
        }
        Write-Host "mizban install: checksum verified ($actual)"

        $dir = if ($env:MIZBAN_INSTALL_DIR) { $env:MIZBAN_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'mizban\bin' }
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $target = Join-Path $dir 'mizban.exe'
        Move-Item -Force -LiteralPath $download -Destination $target
        Write-Host "mizban install: installed $target"

        $sameDir = { param($p) $p -and ($p.TrimEnd('\') -ieq $dir.TrimEnd('\')) }
        if ($env:MIZBAN_NO_MODIFY_PATH -ne '1') {
            # Edit the registry value directly to keep its type (REG_EXPAND_SZ)
            # and any unexpanded %VARIABLES% in it.
            $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
            try {
                $current = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
                $entries = @($current -split ';' | Where-Object { $_ })
                if (-not ($entries | Where-Object { & $sameDir $_ })) {
                    $kind = if ($current) { $key.GetValueKind('Path') } else { [Microsoft.Win32.RegistryValueKind]::ExpandString }
                    $key.SetValue('Path', (($entries + $dir) -join ';'), $kind)
                    # Notify running programs (Explorer, new terminals) of the change.
                    [Environment]::SetEnvironmentVariable('MIZBAN_INSTALLER_REFRESH', '1', 'User')
                    [Environment]::SetEnvironmentVariable('MIZBAN_INSTALLER_REFRESH', $null, 'User')
                    Write-Host "mizban install: added $dir to your user PATH (open a new terminal to use it)"
                }
            } finally {
                $key.Close()
            }
        }
        if (-not (($env:Path -split ';') | Where-Object { & $sameDir $_ })) {
            $env:Path = "$env:Path;$dir"
        }

        & $target --version
        if ($LASTEXITCODE -ne 0) {
            throw "mizban install: '$target --version' failed with exit code $LASTEXITCODE"
        }
    } finally {
        Remove-Item -Recurse -Force -LiteralPath $tmp -ErrorAction SilentlyContinue
    }
}

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Use an environment variable on non-Windows systems.' }
$secret = Read-Host 'OpenAI organization Admin Key (hidden)' -AsSecureString
try {
    if ($secret.Length -lt 15) { throw 'An organization Admin Key is required.' }
    $dir = Join-Path $HOME '.config\magpie-openai-spend'
    [System.IO.Directory]::CreateDirectory($dir) | Out-Null
    $file = Join-Path $dir 'admin-key.dpapi'
    $tmp = Join-Path $dir ('admin-key-' + [guid]::NewGuid().ToString('N') + '.tmp')
    try {
        [System.IO.File]::WriteAllText($tmp, ($secret | ConvertFrom-SecureString))
        if ([System.IO.File]::Exists($file)) { [System.IO.File]::Replace($tmp, $file, $null) }
        else { [System.IO.File]::Move($tmp, $file) }
    } finally {
        if ([System.IO.File]::Exists($tmp)) { [System.IO.File]::Delete($tmp) }
    }
    Write-Output 'Saved for this Windows user. No key was added to Magpie provider settings.'
} finally {
    $secret.Dispose()
}

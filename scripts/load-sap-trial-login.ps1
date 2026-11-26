$credentialPath = Join-Path $PSScriptRoot '..\config\sap-trial-login.env'
if (-not (Test-Path -LiteralPath $credentialPath -PathType Leaf)) {
    throw "SAP trial login file is missing: $credentialPath"
}

$values = @{}
$allowed = @('SAP_DIAG_ADDR', 'SAP_DIAG_USER', 'SAP_DIAG_PASSWORD', 'SAP_DIAG_CLIENT', 'SAP_DIAG_LANGUAGE')
foreach ($line in Get-Content -LiteralPath $credentialPath) {
    if ($line -match '^\s*(#|$)') { continue }
    if ($line -notmatch '^([A-Z_]+)=(.*)$' -or $Matches[1] -notin $allowed) {
        throw "Invalid SAP trial login entry in $credentialPath"
    }
    $name = $Matches[1]
    $value = $Matches[2]
    if ($value.Length -ge 2 -and $value.StartsWith('"') -and $value.EndsWith('"')) {
        $value = $value.Substring(1, $value.Length - 2)
    }
    if ($values.ContainsKey($name)) { throw "Duplicate SAP trial login entry: $name" }
    $values[$name] = $value
}
if (-not $values['SAP_DIAG_USER'] -or -not $values['SAP_DIAG_PASSWORD']) {
    throw 'SAP trial login file must contain SAP_DIAG_USER and SAP_DIAG_PASSWORD'
}
foreach ($name in $values.Keys) {
    [Environment]::SetEnvironmentVariable($name, $values[$name], 'Process')
}
Write-Host 'Loaded SAP trial login into this PowerShell process (values hidden).'

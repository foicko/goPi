$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    Write-Host "[1/4] Building tutorial React app..."
    npm.cmd --prefix tutorial run build
    if ($LASTEXITCODE -ne 0) {
        throw "tutorial build failed with exit code $LASTEXITCODE"
    }

    Write-Host "[2/4] Cleaning old remote assets on lightsail-seoul..."
    ssh lightsail-seoul "sudo mkdir -p /var/www/gopi-tutorial && sudo chown -R admin:admin /var/www/gopi-tutorial && rm -rf /var/www/gopi-tutorial/assets /var/www/gopi-tutorial/icons"
    if ($LASTEXITCODE -ne 0) {
        throw "remote prepare failed with exit code $LASTEXITCODE"
    }

    Write-Host "[3/4] Uploading tutorial/dist to lightsail-seoul:/var/www/gopi-tutorial/..."
    scp -r tutorial/dist/* lightsail-seoul:/var/www/gopi-tutorial/
    if ($LASTEXITCODE -ne 0) {
        throw "scp upload failed with exit code $LASTEXITCODE"
    }

    Write-Host "[4/4] Fixing remote read/traverse permissions for Caddy..."
    ssh lightsail-seoul "chmod -R a+rX /var/www/gopi-tutorial"
    if ($LASTEXITCODE -ne 0) {
        throw "remote chmod failed with exit code $LASTEXITCODE"
    }

    Write-Host "Deployed successfully: https://3.38.106.50:25100"
}
finally {
    Pop-Location
}

param(
    [int]$Port = 18449,
    [switch]$KeepArtifacts
)

$ErrorActionPreference = 'Stop'
$suffix = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
$image = "unimap-v2:closure-$suffix"
$container = "unimap-v2-closure-$suffix"
$volume = "unimap-v2-closure-$suffix"
$root = Split-Path -Parent $PSScriptRoot
$config = Join-Path $root 'configs\config.docker.yaml'
$base = "http://127.0.0.1:$Port"

function Wait-Healthy {
    param([string]$Name)
    for ($i = 0; $i -lt 40; $i++) {
        $status = docker inspect --format '{{.State.Health.Status}}' $Name 2>$null
        if ($status -eq 'healthy') { return }
        if ($status -eq 'unhealthy') { throw "container became unhealthy" }
        Start-Sleep -Seconds 1
    }
    throw "health check timed out"
}

try {
    docker build -t $image $root
    docker volume create $volume | Out-Null
    docker run --rm -v "${volume}:/app/data" $image sh -c 'head -c 32 /dev/urandom > /app/data/hmac.secret && chmod 600 /app/data/hmac.secret'
    $apiKey = (docker run --rm -e UNIMAP_HMAC_SECRET_FILE=/app/data/hmac.secret -v "${volume}:/app/data" $image ./unimap-cli apikey `
        -store /app/data/api_keys.json -description docker-closure `
        -permissions api:read,api:execute,api:write -expires 1h | Select-Object -Last 1).Trim()
    if ([string]::IsNullOrWhiteSpace($apiKey)) { throw 'API key bootstrap returned an empty key' }

    docker run -d --name $container --read-only --tmpfs /tmp:rw,noexec,nosuid,size=16m `
        -e UNIMAP_HMAC_SECRET_FILE=/app/data/hmac.secret `
        -p "127.0.0.1:${Port}:8449" -v "${volume}:/app/data" `
        --mount "type=bind,source=$config,target=/app/configs/config.docker.yaml,readonly" `
        $image ./unimap-web -config /app/configs/config.docker.yaml | Out-Null
    Wait-Healthy $container

    $uid = (docker exec $container id -u).Trim()
    if ($uid -eq '0') { throw 'container is running as root' }

    $headers = @{ 'X-API-Key' = $apiKey; 'Content-Type' = 'application/json' }
    Invoke-RestMethod -Method Post -Uri "$base/api/v2/auth/fofa/apikey" -Headers $headers `
        -Body '{"api_key":"docker-fixture-key","email":"fixture@example.test"}' | Out-Null
    Invoke-RestMethod -Method Post -Uri "$base/api/v2/query" -Headers $headers `
        -Body '{"queries":{"fixture-engine":"port=443"},"page_size":1}' | Out-Null

    docker exec $container sh -c 'test -s /app/data/engine_credentials.enc && test -s /app/data/engine_credentials.key && test -n "$(find /app/data/results -type f -name "*.json" -print -quit)"'
    $before = (docker exec $container sha256sum /app/data/engine_credentials.enc).Split(' ')[0]

    docker restart $container | Out-Null
    Wait-Healthy $container
    $after = (docker exec $container sha256sum /app/data/engine_credentials.enc).Split(' ')[0]
    if ($before -ne $after) { throw 'credential snapshot changed across restart' }
    $auth = Invoke-RestMethod -Method Get -Uri "$base/api/v2/auth/status" -Headers @{ 'X-API-Key' = $apiKey }
    $authJson = $auth | ConvertTo-Json -Depth 8 -Compress
    if ($authJson -notmatch 'fofa') { throw 'FOFA credential was not restored after restart' }

    [pscustomobject]@{
        image = $image
        container = $container
        uid = $uid
        health = 'healthy'
        read_only_rootfs = $true
        credential_sha256 = $after
        persistence = 'credential and result snapshots survived restart'
    } | ConvertTo-Json -Depth 4
}
finally {
    if (-not $KeepArtifacts) {
        docker rm -f $container 2>$null | Out-Null
        docker volume rm $volume 2>$null | Out-Null
        docker image rm $image 2>$null | Out-Null
    }
}

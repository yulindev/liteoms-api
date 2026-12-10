# 真实 MySQL 回归入口；连接信息只从当前进程环境读取，不输出凭据。
[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
if ([string]::IsNullOrWhiteSpace($env:LITEOMS_TEST_DSN)) {
    throw '请先设置 LITEOMS_TEST_DSN；集成测试入口禁止将数据库测试跳过视为成功。'
}
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    Write-Host '执行真实 MySQL 集成测试（随机隔离库，结束后清理）'
    go test ./... -count=1
    if ($LASTEXITCODE -ne 0) { throw '集成测试失败' }
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw '静态检查失败' }
    go build ./...
    if ($LASTEXITCODE -ne 0) { throw '构建失败' }
    Write-Host '集成测试、静态检查及构建通过'
} finally {
    Pop-Location
}

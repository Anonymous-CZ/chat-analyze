<#
.SYNOPSIS
  构建 chat-analyze 单文件可执行程序。

.DESCRIPTION
  产物是一个 exe，内含 CLI、本地服务、索引与 AI；前端构建产物通过 go:embed 打进二进制。
  需要 Go 1.21+ 与 gcc（go-sqlite3 / silk / lame 依赖 cgo）。

.EXAMPLE
  .\build.ps1
  .\build.ps1 -WithWeb -Output D:\release
#>
param(
  [string]$Output = "dist",
  [switch]$WithWeb,
  [switch]$SkipWeb,
  [string]$Version = "0.1.0"
)

$ErrorActionPreference = "Stop"
$root = $PSScriptRoot
Set-Location $root

# 时间戳不能含空格：-ldflags 会被 PowerShell 拆成多个参数，导致链接器收到裸参数。
$buildTime = (Get-Date).ToString("yyyyMMdd-HHmmss")

Write-Host "==> 检查工具链" -ForegroundColor Cyan
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
  throw "未找到 go，请安装 Go 1.21+"
}
if (-not (Get-Command gcc -ErrorAction SilentlyContinue)) {
  Write-Warning "未找到 gcc：go-sqlite3 / silk / lame 需要 cgo，构建可能失败。建议安装 tdm-gcc 或 MSYS2。"
}

$env:CGO_ENABLED = "1"

if ($WithWeb) {
  Write-Host "==> 构建前端" -ForegroundColor Cyan
  if (-not (Get-Command npm -ErrorAction SilentlyContinue)) {
    throw "未找到 npm，无法构建前端"
  }
  Push-Location (Join-Path $root "web")
  if (-not (Test-Path "node_modules")) {
    npm install --no-fund --no-audit
    if ($LASTEXITCODE -ne 0) { throw "npm install 失败" }
  }
  npm run build
  if ($LASTEXITCODE -ne 0) { throw "前端构建失败" }
  Pop-Location

  # 把 web/dist 同步到 go:embed 目录（只保留构建产物，清掉上一次的旧 chunk）
  $webDist = Join-Path $root "web/dist"
  $embedDir = Join-Path $root "internal/server/webdist"
  if (-not (Test-Path $webDist)) { throw "未找到 web/dist，前端构建可能失败" }
  New-Item -ItemType Directory -Force -Path $embedDir | Out-Null
  # 逐个用 -LiteralPath 删除：部分 PowerShell 7 环境不接受管道传入目录对象，
  # 直接 Get-ChildItem | Remove-Item 会报「输入对象无法绑定到该命令的任何参数」。
  Get-ChildItem $embedDir -Force | ForEach-Object { Remove-Item -LiteralPath $_.FullName -Recurse -Force }
  Copy-Item -Recurse -Force (Join-Path $webDist "*") $embedDir
  Write-Host "    前端产物已同步到 internal/server/webdist" -ForegroundColor DarkGray
} elseif ($SkipWeb) {
  Write-Host "==> 跳过前端构建（使用已有 internal/server/webdist）" -ForegroundColor DarkGray
}

if (-not (Test-Path (Join-Path $root "internal/server/webdist/index.html"))) {
  Write-Warning "internal/server/webdist 为空：程序能启动但界面会提示前端未构建。加 -WithWeb 重新打包。"
}

Write-Host "==> 构建 chat-analyze.exe" -ForegroundColor Cyan
New-Item -ItemType Directory -Force -Path $Output | Out-Null

$ldflags = "-s -w -X main.version=$Version -X main.buildTime=$buildTime"
go build -tags sqlite_fts5 -trimpath -ldflags $ldflags -o (Join-Path $Output "chat-analyze.exe") ./cmd/chat-analyze
if ($LASTEXITCODE -ne 0) { throw "构建失败" }

Copy-Item -Force "README.md" (Join-Path $Output "README.md")
if (Test-Path "docs") {
  Copy-Item -Recurse -Force "docs" (Join-Path $Output "docs")
}

$size = [math]::Round((Get-Item (Join-Path $Output "chat-analyze.exe")).Length / 1MB, 1)
Write-Host "==> 完成：$Output\chat-analyze.exe ($size MB)" -ForegroundColor Green
Write-Host "    下一步：.\$Output\chat-analyze.exe list" -ForegroundColor Green

# 内置 ffmpeg（精简版）

微信 4.x 的 wxgf 原图内部是 HEVC，浏览器和纯 Go 都无法解码。这里放一份精简版
`ffmpeg.exe`，通过 `//go:embed` 打进二进制，首次运行时释放到
`%LOCALAPPDATA%\chat-analyze\bin\ffmpeg.exe`。

- 版本：ffmpeg 9.1（MSYS2 mingw64 构建，仅保留 hevc 解码/解封装、mjpeg 编码、pipe）
- 体积：8,121,856 字节
- sha256：`6bcae291662b91a234b405ceb9979f2447d8f41870c3915f9eb62d2998463bc8`
- 能力：hevc 解码 ✓ / hevc 解封装 ✓ / mjpeg 编码 ✓ / pipe ✓ / image2 ✓

替换方式：把新的 `ffmpeg.exe` 放到本目录覆盖即可；运行时会按 sha256 重新释放。

许可：本二进制为 **LGPL-2.1-or-later** 构建（configure 未启用 `--enable-gpl` /
`--enable-version3` / `--enable-nonfree`）。完整 configure 参数、源码获取方式、许可全文位置
见仓库根目录 [`THIRD_PARTY_NOTICES.md`](../../../THIRD_PARTY_NOTICES.md)。
替换后请用 `ffmpeg.exe -version` 核对 `configuration:` 一行，若出现 GPL/version3/nonfree
选项，整个产物将受 GPL 约束，本项目不能再以 MIT 发布。

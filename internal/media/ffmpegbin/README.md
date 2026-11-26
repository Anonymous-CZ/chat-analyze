# 内置 ffmpeg（精简版）

微信 4.x 的 wxgf 原图内部是 HEVC，浏览器和纯 Go 都无法解码。这里放一份精简版
`ffmpeg.exe`，通过 `//go:embed` 打进二进制，首次运行时释放到
`%LOCALAPPDATA%\chat-analyze\bin\ffmpeg.exe`。

- 版本：ffmpeg 9.1（MSYS2 mingw64 构建，仅保留 hevc 解码/解封装、mjpeg 编码、pipe）
- 体积：8,121,856 字节
- sha256：`6bcae291662b91a234b405ceb9979f2447d8f41870c3915f9eb62d2998463bc8`
- 能力：hevc 解码 ✓ / hevc 解封装 ✓ / mjpeg 编码 ✓ / pipe ✓ / image2 ✓

替换方式：把新的 `ffmpeg.exe` 放到本目录覆盖即可；运行时会按 sha256 重新释放。
裁剪参数见旧项目 `wechatDataBackup-main/pkg/wechat/ffmpegbin/README.md`。
再分发时请遵守 ffmpeg 的 LGPL/GPL 许可条款。

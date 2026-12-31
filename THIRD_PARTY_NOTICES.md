# 第三方组件与许可声明

本仓库的**自有代码**以 MIT 许可发布，见 [`LICENSE`](LICENSE)。

构建产物 `chat-analyze.exe` 是单文件二进制，内含下列第三方代码。各组件的版权归其作者所有，
按各自的条款使用；本文件用于履行这些条款要求的署名、许可副本与源码获取方式等义务。

**重新分发构建产物时，必须一并保留本文件与 `licenses/` 目录。**

---

## 一、随产物分发的独立可执行文件

### FFmpeg 9.1 —— LGPL-2.1-or-later

| 项 | 内容 |
| --- | --- |
| 文件 | `internal/media/ffmpegbin/ffmpeg.exe`（`go:embed` 打入二进制，首次运行时释放到 `%LOCALAPPDATA%\chat-analyze\bin\ffmpeg.exe`） |
| 用途 | 仅解码微信 4.x 的 `.wxgf`/HEVC 原图并转码为 JPEG，以独立子进程方式调用 |
| 版权 | Copyright (c) 2000-2026 the FFmpeg developers |
| 许可 | GNU Lesser General Public License v2.1 or later，全文见 [`licenses/LGPL-2.1.txt`](licenses/LGPL-2.1.txt) |

该二进制由 **未修改的 FFmpeg 9.1 源码**通过 configure 选项裁剪功能后构建，
未启用任何 GPL / version3 / nonfree 组件（因此**不是** GPL 构建）：

```text
--disable-everything --disable-network --disable-doc --disable-debug
--disable-autodetect --disable-programs --enable-ffmpeg
--enable-decoder='hevc,h264,mjpeg,png,bmp,webp' --enable-encoder=mjpeg
--enable-demuxer='hevc,image2,mov,matroska' --enable-muxer='image2,mjpeg'
--enable-parser='hevc,h264' --enable-protocol='pipe,file,fd' --enable-swscale
--enable-filter='scale,format,crop,null' --enable-static --disable-shared
--pkg-config-flags=--static --extra-ldflags=-static
```

- 构建环境：gcc 16.2.0（MSYS2 mingw64）
- sha256：`6bcae291662b91a234b405ceb9979f2447d8f41870c3915f9eb62d2998463bc8`
- **对应源码**：上游发布包 <https://ffmpeg.org/releases/ffmpeg-9.1.tar.xz>。
  用上面的配置重新 configure / make 即可得到同等二进制（构建过程可复现）。
  若该地址失效，请通过仓库 Issue 索取源码副本，作者会提供。
- 该可执行文件与 `chat-analyze` 之间只有进程间调用，未链接为单一作品，
  因此不触发 LGPL 对本项目自有代码的传染。

---

## 二、静态编译进 `chat-analyze.exe` 的库

下表组件以源码形式静态编译进单文件产物（cgo）。

| 组件 | 版本 | 许可 | 说明 |
| --- | --- | --- | --- |
| LAME（经 `github.com/git-jiadong/go-lame`） | 3.100 | LGPL-2.0-or-later | mp3 编码，`clame/` 目录内为 LAME 源码 |
| SILK SDK（经 `github.com/git-jiadong/go-silk`） | 内嵌源码，未标注版本号 | BSD 三条款（Skype，含专利免责声明） | 微信语音 silk 解码，见下方全文 |
| SQLite（经 `github.com/mattn/go-sqlite3`） | 3.45.x | Public Domain | 本地索引与 FTS5 |
| `github.com/mattn/go-sqlite3` | v1.14.22 | MIT | cgo 绑定 |
| `github.com/git-jiadong/go-silk` / `go-lame`（Go 封装） | — | MIT | 仅封装层 |

### LAME 3.100 —— LGPL-2.0-or-later

LAME 源码头部声明为「GNU Library General Public License version 2 **or (at your option) any
later version**」，因此也可按 LGPL-2.1 使用；本仓库附带 2.0 与 2.1 两份全文。

- 许可全文：[`licenses/LGPL-2.0.txt`](licenses/LGPL-2.0.txt)
- 源码位置：Go 模块缓存中的 `github.com/git-jiadong/go-lame@<version>/clame/`
  （`go mod download` 即可获得），上游为 <https://lame.sourceforge.io/>。
- 该库以静态链接方式并入产物。为满足 LGPL 关于「可重新链接」的要求，
  **本仓库以 MIT 提供了完整自有源码**，任何人可修改本仓库代码后用上述 LAME 源码重新构建；
  如需目标文件（`.o`）以便替换 LAME，请通过 Issue 索取，作者会提供。

### SILK SDK —— BSD 三条款（Skype Limited）

```text
Copyright (c) 2006-2012, Skype Limited. All rights reserved.
Redistribution and use in source and binary forms, with or without
modification, (subject to the limitations in the disclaimer below)
are permitted provided that the following conditions are met:
- Redistributions of source code must retain the above copyright notice,
this list of conditions and the following disclaimer.
- Redistributions in binary form must reproduce the above copyright
notice, this list of conditions and the following disclaimer in the
documentation and/or other materials provided with the distribution.
- Neither the name of Skype Limited, nor the names of specific
contributors, may be used to endorse or promote products derived from
this software without specific prior written permission.
NO EXPRESS OR IMPLIED LICENSES TO ANY PARTY'S PATENT RIGHTS ARE GRANTED
BY THIS LICENSE. THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND
CONTRIBUTORS ''AS IS'' AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING,
BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND
FITNESS FOR A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE
COPYRIGHT OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT,
INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT
NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF
USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON
ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

---

## 三、其余 Go 依赖

| 模块 | 版本 | 许可 |
| --- | --- | --- |
| `github.com/shirou/gopsutil/v3` | v3.24.2 | BSD-3-Clause |
| `golang.org/x/crypto` | v0.23.0 | BSD-3-Clause |
| `golang.org/x/sys` | v0.20.0 | BSD-3-Clause |
| `google.golang.org/protobuf` | v1.31.0 | BSD-3-Clause |
| `github.com/klauspost/compress` | v1.17.11 | Apache-2.0 / BSD-3-Clause / MIT（三选一） |
| `github.com/lufia/plan9stats` | v0.0.0-20211012122336 | BSD-3-Clause |
| `github.com/tklauser/go-sysconf` | v0.3.12 | BSD-3-Clause |
| `github.com/tklauser/numcpus` | v0.6.1 | Apache-2.0 |
| `github.com/shoenig/go-m1cpu` | v0.1.6 | MPL-2.0（未修改使用，仅文件级 copyleft） |
| `github.com/go-ole/go-ole` | v1.2.6 | MIT |
| `github.com/power-devops/perfstat` | v0.0.0-20210106213030 | MIT |
| `github.com/yusufpapurcu/wmi` | v1.2.4 | MIT |

## 四、前端依赖（构建期，产物已内嵌进二进制）

| 包 | 版本 | 许可 |
| --- | --- | --- |
| `react` / `react-dom` | 19.x | MIT |
| `@tanstack/react-query` | 5.x | MIT |
| `recharts` | 2.x | MIT |
| `clsx` / `tailwind-merge` | 2.x | MIT |
| `class-variance-authority` | 0.7.x | Apache-2.0 |
| `lucide-react` | 0.469.x | ISC |
| `@floating-ui/react` 及其 `react-dom`、`dom`、`core`、`utils` 子包 | 0.27.16（子包见锁文件） | [MIT](licenses/Floating-UI.txt) |
| `tabbable` | 6.5.3 | [MIT](licenses/tabbable.txt) |
| `vite` | 5.x | MIT |
| `typescript` | 5.6.x | Apache-2.0 |
| `tailwindcss` / `autoprefixer` / `postcss` | 3.4.x / 10.x / 8.x | MIT |
| `@vitejs/plugin-react` / `tailwindcss-animate` | — | MIT |

前端依赖树中不存在 GPL / AGPL / LGPL 组件，全部为 MIT / ISC / Apache-2.0 级别的宽松许可。

---

## 五、维护说明

- 新增带 C 源码的依赖、替换 `ffmpeg.exe`、或升级上表版本时，请同步更新本文件。
- 替换 `ffmpeg.exe` 时必须确认新构建仍未启用 `--enable-gpl` / `--enable-version3` / `--enable-nonfree`；
  若启用，整个产物将受 GPL 约束，本项目不能再以 MIT 发布。可用
  `.\internal\media\ffmpegbin\ffmpeg.exe -version` 查看 `configuration:` 一行核对。
- 本文件是许可合规声明，不构成法律意见。

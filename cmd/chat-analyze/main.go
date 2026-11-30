// Command chat-analyze 是唯一入口：list / keys / export / serve / up / doctor / probe。
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chenz/chat-analyze/internal/app"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/server"
	"github.com/chenz/chat-analyze/internal/source"

	// 注册全部来源适配器（空白导入是有意的：注册发生在 init）。
	_ "github.com/chenz/chat-analyze/internal/source/all"
)

var (
	version   = "dev"
	buildTime = "unknown"
)

func main() {
	log.SetFlags(log.Ltime)

	// 双击运行（没有参数）：直接一键启动，而不是打印帮助后立刻退出。
	// 双击时控制台窗口在进程结束后就消失，所以出错必须停下来等用户看清。
	if len(os.Args) < 2 {
		if err := cmdServe(nil, true); err != nil {
			fmt.Fprintln(os.Stderr, "\n启动失败:", err)
			pause()
			os.Exit(1)
		}
		return
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "list":
		err = cmdList(args)
	case "keys":
		err = cmdKeys(args)
	case "export":
		err = cmdExport(args)
	case "serve":
		err = cmdServe(args, false)
	case "up":
		err = cmdServe(args, true)
	case "doctor":
		err = cmdDoctor(args)
	case "probe":
		err = cmdProbe(args)
	case "version", "-v", "--version":
		fmt.Printf("chat-analyze %s (built %s)\n", version, buildTime)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

// pause 只在真正的控制台里等待回车：
// 双击运行时窗口会随进程退出而消失，停一下才能看到错误信息；
// 被脚本/管道调用时（非字符设备）直接返回，避免卡住自动化流程。
func pause() {
	st, err := os.Stdout.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return
	}
	fmt.Print("按回车键退出…")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func usage() {
	fmt.Print(`chat-analyze —— 本地聊天记录解析与 AI 分析

用法:
  chat-analyze <命令> [参数]

命令:
  list                        列出本机可导出的账号
  keys    [-account 名字]     只提取并校验数据库密钥
  export  [-out 目录] [-full] 导出为标准化归档
  serve   [-data 目录]        启动本地查询服务
  up      [-data 目录]        一键启动：自动找数据、建索引、开浏览器
  doctor                      环境自检
  probe   [-session 会话ID]   语音库探针：确认 4.x 语音位置与转写存放方式

通用参数:
  -data <目录>                归档根目录（默认 ./data）
  -ffmpeg <路径>              指定 ffmpeg
  -cache <目录>               媒体转码缓存目录（默认数据根旁的 media-cache）
  -manual <路径>              手工指定账号数据目录
`)
}

type commonFlags struct {
	data     string
	out      string
	ffmpeg   string
	cache    string
	manual   string
	full     bool
	addr     string
	open     bool
	filter   string
	stickers bool
	// 媒体处理档位与图片转码时机，与 Web 导出向导保持一致。
	speed       string
	deferImages bool
	sessions    string
}

func bindCommon(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.data, "data", "data", "归档根目录")
	fs.StringVar(&c.out, "out", "", "导出输出目录（默认同 -data）")
	fs.StringVar(&c.ffmpeg, "ffmpeg", "", "ffmpeg 路径")
	fs.StringVar(&c.cache, "cache", "", "媒体转码缓存目录（默认数据根旁的 media-cache）")
	fs.StringVar(&c.manual, "manual", "", "手工指定账号数据目录")
	fs.StringVar(&c.filter, "account", "", "只处理指定账号")
	fs.BoolVar(&c.full, "full", false, "全量导出（忽略增量水位）")
	fs.StringVar(&c.addr, "addr", "127.0.0.1:8099", "监听地址")
	fs.BoolVar(&c.open, "open", false, "启动后自动打开浏览器")
	// 表情图的 CDN 地址带签名，导出后立刻抓才抓得到，所以默认开启。
	fs.BoolVar(&c.stickers, "stickers", true, "导出后立刻下载表情包（地址有时效）")
	fs.StringVar(&c.speed, "speed", "safe", "媒体处理档位：safe / balanced / max")
	fs.BoolVar(&c.deferImages, "defer-images", false, "图片先不转码（保留 wxgf，查看时按需转码，最快）")
	fs.StringVar(&c.sessions, "sessions", "", "只导出这些会话（逗号分隔的会话 ID，片段快照独立落盘）")
	return c
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	c := bindCommon(fs)
	_ = fs.Parse(args)

	ctx := context.Background()
	found := 0
	for _, src := range source.All() {
		accounts, err := src.Discover(ctx, source.DiscoverOptions{ManualPath: c.manual})
		if err != nil {
			fmt.Printf("%s：%v\n", src.DisplayName(), err)
			continue
		}
		for _, a := range accounts {
			found++
			state := "可用"
			if !a.Available {
				state = "不可用"
			}
			fmt.Printf("[%s] %-12s %-28s %-8s %s\n", src.DisplayName(), a.ID, a.DisplayName, state, a.Note)
		}
	}
	if found == 0 {
		fmt.Println("未发现可导出的账号。请确认聊天软件已登录，或用 -manual 指定数据目录。")
	}
	return nil
}

func cmdKeys(args []string) error {
	fs := flag.NewFlagSet("keys", flag.ExitOnError)
	c := bindCommon(fs)
	keyHex := fs.String("key", "", "手工指定 32 字节 hex 密钥")
	keyFile := fs.String("keys", "", "手工密钥文件（每行 相对路径=hex）")
	_ = fs.Parse(args)

	_ = keyHex
	_ = keyFile
	ctx := context.Background()
	for _, src := range source.All() {
		accounts, err := src.Discover(ctx, source.DiscoverOptions{ManualPath: c.manual})
		if err != nil {
			continue
		}
		for _, a := range accounts {
			fmt.Printf("== %s / %s ==\n", src.DisplayName(), a.ID)
			for _, chk := range src.Diagnose(ctx) {
				fmt.Printf("  %-14s [%s] %s %s\n", chk.Name, chk.Status, chk.Detail, chk.Hint)
			}
		}
	}
	return nil
}

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	c := bindCommon(fs)
	_ = fs.Parse(args)

	out := c.out
	if out == "" {
		out = c.data
	}
	sessions := splitSessions(c.sessions)
	// 导出到 -data 指定的数据根 = 合并进主归档（只替换勾选的会话）；
	// 导出到别的目录没有可合并的旧归档，写成独立快照，避免误覆盖别人的归档。
	snapshot := len(sessions) > 0 && !app.SamePath(out, c.data)
	if snapshot {
		out = filepath.Join(out, "partial-"+time.Now().Format("20060102-150405"))
		fmt.Printf("片段快照 → %s（主归档未改动；用 up -data 该目录打开）\n", out)
	}

	ctx := context.Background()
	exported := 0
	for _, src := range source.All() {
		accounts, err := src.Discover(ctx, source.DiscoverOptions{ManualPath: c.manual})
		if err != nil || len(accounts) == 0 {
			continue
		}
		for _, a := range accounts {
			if c.filter != "" && a.ID != c.filter {
				continue
			}
			if !a.Available {
				fmt.Printf("跳过 %s：%s\n", a.ID, a.Note)
				continue
			}
			if len(sessions) > 0 && exported > 0 {
				fmt.Println("按会话导出一次只能导出一个账号，已跳过其余账号")
				continue
			}
			fmt.Printf("导出 %s / %s ...\n", src.DisplayName(), a.ID)
			manifest, err := src.Export(ctx, a, out, model.ExportOptions{
				Full:         c.full,
				WithMedia:    true,
				FFmpegPath:   c.ffmpeg,
				MediaWorkers: app.SpeedWorkers(c.speed),
				DeferImages:  c.deferImages,
				Sessions:     sessions,
			}, func(p model.Progress) {
				if p.Err != "" {
					fmt.Printf("  ! %s %s: %s\n", p.Phase, p.Message, p.Err)
					return
				}
				if p.Total > 0 {
					fmt.Printf("\r  %s %d/%d %s", p.Phase, p.Current, p.Total, p.Message)
					if p.Current >= p.Total {
						fmt.Println()
					}
				} else if p.Message != "" {
					fmt.Printf("\r  %s %s          \n", p.Phase, p.Message)
				}
			})
			if err != nil {
				fmt.Printf("  失败: %v\n", err)
				continue
			}
			exported++
			fmt.Printf("  完成：%d 个会话 / %d 条消息 / %d 个附件\n",
				manifest.Sessions, manifest.Messages, manifest.Attachments)
			if v := manifest.Extra["wechat:mediaDeferred"]; v != "" {
				fmt.Printf("  其中 %s 张图未转码（查看时按需转码）\n", v)
			}
			if v := manifest.Extra["wechat:mediaFailed"]; v != "" {
				fmt.Printf("  其中 %s 个附件未还原\n", v)
			}
			if len(sessions) > 0 && !snapshot {
				fmt.Printf("  已合并进主归档：更新 %d 个会话，其它会话保持不变\n", len(sessions))
			}
		}
	}

	if c.stickers && !snapshot {
		runStickerFetch(ctx, out, c.ffmpeg, c.cache)
	}
	return nil
}

// splitSessions 解析 -sessions 的逗号分隔列表。
func splitSessions(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// runStickerFetch 导出后立刻抓表情：CDN 地址带签名，晚几天就失效。
func runStickerFetch(ctx context.Context, dataRoot, ffmpeg, cacheDir string) {
	svc, err := app.New(app.Config{
		DataRoot:      dataRoot,
		FFmpegPath:    ffmpeg,
		MediaCacheDir: cacheDir,
		Version:       version,
	})
	if err != nil {
		fmt.Println("  跳过表情下载：", err)
		return
	}
	defer svc.Close()

	fmt.Println("正在建索引以便识别表情…")
	if _, err := svc.Sync(ctx); err != nil {
		fmt.Println("  跳过表情下载：", err)
		return
	}
	if err := svc.StartStickerSync(); err != nil {
		fmt.Println("  跳过表情下载：", err)
		return
	}

	// 等后台任务结束：串行下载，几百张通常一两分钟。
	for {
		job := svc.StickerJob()
		if !job.Running {
			fmt.Println("  表情：", job.Message)
			if job.Error != "" {
				fmt.Println("  失败：", job.Error)
			}
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func cmdServe(args []string, oneShot bool) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	c := bindCommon(fs)
	rebuild := fs.Bool("rebuild", false, "强制重建索引")
	_ = fs.Parse(args)

	dataRoot := c.data
	explicitData := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "data" {
			explicitData = true
		}
	})
	if !explicitData {
		dataRoot = resolveDataRoot(c.data)
	}

	svc, err := app.New(app.Config{
		DataRoot:      dataRoot,
		FFmpegPath:    c.ffmpeg,
		MediaCacheDir: c.cache,
		Version:       version,
		BuildTime:     buildTime,
	})
	if err != nil {
		return err
	}
	defer svc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if *rebuild {
		if _, err := svc.Rebuild(ctx); err != nil {
			return err
		}
	}
	st, err := svc.Sync(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("索引就绪：%d 个归档（跳过 %d），%d 条消息，用时 %dms\n",
		st.Archives, st.Skipped, st.Messages, st.ElapsedMS)

	if st.Archives == 0 {
		fmt.Printf("\n还没有可用的归档：%s 下是空的。\n", svc.Info().DataRoot)
		fmt.Println("浏览器打开后会直接进入「导出」页，在那里勾选账号并点开始即可，无需再执行命令。")
		fmt.Println("也可以手工执行：chat-analyze.exe export -out .\\data（微信 4.x 建议管理员权限）")
		fmt.Println()
	}

	addr := c.addr
	srv := server.New(svc, log.Default())
	httpSrv, err := srv.Listen(addr)
	if err != nil {
		return err
	}

	url := "http://" + httpSrv.Addr
	if oneShot || c.open {
		if err := openBrowser(url); err != nil {
			fmt.Println("请手动打开:", url)
		} else {
			fmt.Println("已打开浏览器:", url)
		}
	}
	fmt.Println("按 Ctrl+C 退出；关闭这个窗口会同时停止本地服务")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	fmt.Println("\n正在关闭…")
	shutdownCtx, cc := context.WithTimeout(context.Background(), 5*time.Second)
	defer cc()
	_ = httpSrv.Shutdown(shutdownCtx)
	return nil
}

// resolveDataRoot 在没显式指定 -data 时找一个真正有归档的目录。
//
// 双击运行时工作目录是 exe 所在目录（通常是 dist\），而开发时数据往往在
// 仓库根的 data\。依次尝试「工作目录 → 上级目录」可以同时照顾两种场景。
func resolveDataRoot(def string) string {
	if hasArchives(def) {
		return def
	}
	exe, err := os.Executable()
	if err != nil {
		return def
	}
	parent := filepath.Join(filepath.Dir(filepath.Dir(exe)), "data")
	if hasArchives(parent) {
		return parent
	}
	return def
}

// hasArchives 判断目录下是否存在 <source>/<account>/manifest.json。
func hasArchives(dir string) bool {
	srcs, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, src := range srcs {
		if !src.IsDir() {
			continue
		}
		accounts, err := os.ReadDir(filepath.Join(dir, src.Name()))
		if err != nil {
			continue
		}
		for _, acc := range accounts {
			if !acc.IsDir() {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, src.Name(), acc.Name(), "manifest.json")); err == nil {
				return true
			}
		}
	}
	return false
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	c := bindCommon(fs)
	_ = fs.Parse(args)

	ctx := context.Background()
	fmt.Println("== 环境自检 ==")
	exitBad := false
	for _, src := range source.All() {
		accounts, _ := src.Discover(ctx, source.DiscoverOptions{ManualPath: c.manual})
		fmt.Printf("\n-- %s --\n", src.DisplayName())
		fmt.Printf("  账号数：%d\n", len(accounts))
		for _, chk := range src.Diagnose(ctx) {
			fmt.Printf("  %-16s [%-4s] %s\n", chk.Name, chk.Status, chk.Detail)
			if chk.Hint != "" {
				fmt.Printf("  %-16s        ↳ %s\n", "", chk.Hint)
			}
			if chk.Status == source.StatusFail {
				exitBad = true
			}
		}
	}
	fmt.Printf("\n归档目录：%s\n", c.data)
	if exitBad {
		return fmt.Errorf("存在未通过的检查项，请按提示处理")
	}
	fmt.Println("全部检查通过")
	return nil
}

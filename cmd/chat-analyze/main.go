// Command chat-analyze 是唯一入口：list / keys / export / serve / up / doctor。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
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
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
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

通用参数:
  -data <目录>                归档根目录（默认 ./data）
  -ffmpeg <路径>              指定 ffmpeg
  -manual <路径>              手工指定账号数据目录
`)
}

type commonFlags struct {
	data   string
	out    string
	ffmpeg string
	manual string
	full   bool
	addr   string
	open   bool
	filter string
}

func bindCommon(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.data, "data", "data", "归档根目录")
	fs.StringVar(&c.out, "out", "", "导出输出目录（默认同 -data）")
	fs.StringVar(&c.ffmpeg, "ffmpeg", "", "ffmpeg 路径")
	fs.StringVar(&c.manual, "manual", "", "手工指定账号数据目录")
	fs.StringVar(&c.filter, "account", "", "只处理指定账号")
	fs.BoolVar(&c.full, "full", false, "全量导出（忽略增量水位）")
	fs.StringVar(&c.addr, "addr", "127.0.0.1:8099", "监听地址")
	fs.BoolVar(&c.open, "open", false, "启动后自动打开浏览器")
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

	ctx := context.Background()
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
			fmt.Printf("导出 %s / %s ...\n", src.DisplayName(), a.ID)
			manifest, err := src.Export(ctx, a, out, model.ExportOptions{
				Full:      c.full,
				WithMedia: true,
				FFmpegPath: c.ffmpeg,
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
			fmt.Printf("  完成：%d 个会话 / %d 条消息 / %d 个附件\n",
				manifest.Sessions, manifest.Messages, manifest.Attachments)
		}
	}
	return nil
}

func cmdServe(args []string, oneShot bool) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	c := bindCommon(fs)
	rebuild := fs.Bool("rebuild", false, "强制重建索引")
	_ = fs.Parse(args)

	svc, err := app.New(app.Config{
		DataRoot:   c.data,
		FFmpegPath: c.ffmpeg,
		Version:    version,
		BuildTime:  buildTime,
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
	fmt.Println("按 Ctrl+C 退出")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	fmt.Println("\n正在关闭…")
	shutdownCtx, cc := context.WithTimeout(context.Background(), 5*time.Second)
	defer cc()
	_ = httpSrv.Shutdown(shutdownCtx)
	return nil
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

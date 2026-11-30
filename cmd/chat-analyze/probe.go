package main

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
	"github.com/chenz/chat-analyze/internal/source/wechat"
)

// cmdProbe 是语音库探针：在真实数据上确认 4.x 语音存在哪、有没有转写字段。
//
// 它不做导出，只解密后读 sqlite_master / PRAGMA / 少量元数据，打印结论后退出。
// 存在的理由：微信小版本之间 VoiceInfo 列名与是否保存转写差异很大，
// 先看事实再决定实现分支，比按网上互相矛盾的说法猜要可靠。
func cmdProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	c := bindCommon(fs)
	_ = fs.Parse(args)

	ctx := context.Background()
	src := &wechat.Source{}
	accounts, err := src.Discover(ctx, source.DiscoverOptions{
		ManualPath:         c.manual,
		IncludeUnavailable: true,
	})
	if err != nil {
		return err
	}

	var picked []model.Account
	for _, a := range accounts {
		if c.filter != "" && a.ID != c.filter {
			continue
		}
		picked = append(picked, a)
	}
	if len(picked) == 0 {
		return fmt.Errorf("没有找到可探测的微信账号；用 list 查看，或用 -manual 指定数据目录")
	}

	for _, acc := range picked {
		fmt.Printf("\n== 微信语音探针 / %s ==\n", acc.ID)
		if acc.Version != "" {
			fmt.Printf("版本：%s\n", acc.Version)
		}
		report, err := src.ProbeVoice(ctx, acc, func(p model.Progress) {
			if p.Message != "" {
				fmt.Printf("  %s：%s\n", p.Phase, p.Message)
			}
		})
		if err != nil {
			fmt.Printf("探测失败：%v\n", err)
			continue
		}
		printVoiceProbe(report)
	}
	return nil
}

func printVoiceProbe(r *wechat.VoiceProbeReport) {
	if len(r.MediaDBs) == 0 {
		fmt.Println("\n语音库：无（message/media_*.db 不存在）")
	} else {
		fmt.Println("\n语音库：")
		for _, db := range r.MediaDBs {
			fmt.Printf("  %s\n", db.Path)
			if db.VoiceTable == "" {
				fmt.Printf("    未找到语音表；表清单：%s\n", strings.Join(db.Tables, ", "))
				continue
			}
			fmt.Printf("    语音表：%s（%d 行）\n", db.VoiceTable, db.Rows)
			fmt.Printf("    列：%s\n", strings.Join(db.Columns, ", "))
			fmt.Printf("    疑似转写列：%s\n", orNone(db.TranscriptColumns))
			for _, s := range db.Samples {
				fmt.Printf("    抽样：svr_id=%s local_id=%s chat_name_id=%s create_time=%s data_index=%s 长度=%d 头=%s\n",
					orNone([]string{s.SvrID}), orNone([]string{s.LocalID}), orNone([]string{s.ChatNameID}),
					orNone([]string{s.CreateTime}), orNone([]string{s.DataIndex}), s.DataBytes, orNone([]string{s.HeadHex}))
			}
		}
	}

	if len(r.MessageDBs) > 0 {
		fmt.Println("\n消息库：")
		for _, db := range r.MessageDBs {
			fmt.Printf("  %s  疑似转写列：%s\n", db.Path, orNone(db.TranscriptColumns))
		}
	}

	if len(r.TransTables) > 0 {
		fmt.Println("\n其他库里的语音/转写表：")
		for _, t := range r.TransTables {
			fmt.Printf("  %s / %s  列：%s\n", t.Path, t.Table, strings.Join(t.Columns, ", "))
		}
	}

	if len(r.Notes) > 0 {
		fmt.Println("\n结论：")
		for _, n := range r.Notes {
			fmt.Printf("  - %s\n", n)
		}
	}
}

func orNone(list []string) string {
	var keep []string
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			keep = append(keep, s)
		}
	}
	if len(keep) == 0 {
		return "无"
	}
	return strings.Join(keep, ", ")
}

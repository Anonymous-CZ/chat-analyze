// Command mkfixture 生成一份合成归档，用于本地开发与界面验收。
//
// 严禁把真实聊天数据提交进仓库；需要复现界面问题时用这个工具造数据。
//
// 默认输出到 ./data-demo 而不是 ./data：演示数据不能混进真实归档目录，
// 否则用户会以为自己的聊天记录里多了两个不存在的账号，也会挡住首次的导出引导。
//
//	go run ./cmd/mkfixture
//	go run ./cmd/chat-analyze up -data ./data-demo
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"github.com/git-jiadong/go-lame"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

func main() {
	out := flag.String("out", "./data-demo", "归档根目录")
	flag.Parse()

	if err := buildWechat(*out); err != nil {
		log.Fatal(err)
	}
	if err := buildDingtalk(*out); err != nil {
		log.Fatal(err)
	}
	fmt.Println("已生成合成归档：", *out)
	fmt.Println("查看演示：go run ./cmd/chat-analyze up -data", *out)
}

var partners = []string{"林一舟", "周明", "产品-小柯", "设计-阿岚"}

func buildWechat(root string) error {
	target := filepath.Join(root, "wechat", "wxid_demo")
	w, err := archive.NewWriter(target, archive.Manifest{
		Source: "wechat", Account: "wxid_demo", DisplayName: "演示账号",
		AppVersion: "4.1.0", ToolVersion: "fixture", Full: true,
	})
	if err != nil {
		return err
	}

	now := time.Now()
	for i, name := range partners {
		sid := fmt.Sprintf("wxid_demo_%d", i)
		s := model.Session{
			ID: sid, Source: "wechat", Account: "wxid_demo",
			Name: name, Type: model.SessionPrivate,
			LastAt:   now.Add(-time.Duration(i) * 3 * time.Hour),
			LastText: sampleText(i, 5),
			LastKind: model.KindText,
			Messages: 6,
		}
		if i == 2 {
			s.Type = model.SessionGroup
			s.MemberCount = 12
			s.Name = "版本发布协同群"
		}
		if err := w.WriteSession(s); err != nil {
			return err
		}

		for j := 0; j < 6; j++ {
			// 让 j 越大时间越晚：消息流按时间升序展示，顺序错乱会让演示失真。
			at := now.Add(-time.Duration(i*24+(5-j)) * time.Hour)
			msg := model.Message{
				ID: fmt.Sprintf("%s-%d", sid, j), Source: "wechat", Account: "wxid_demo",
				SessionID: sid, Seq: int64(j), SentAt: at,
				SenderID: sid, SenderName: name, Kind: model.KindText,
				Text: sampleText(i, j),
			}
			if j%3 == 2 {
				msg.IsSelf = true
				msg.SenderID = "wxid_demo"
				msg.SenderName = "我"
			}
			if j == 3 {
				msg.Kind = model.KindImage
				msg.Text = ""
				rel := fmt.Sprintf("attachments/images/demo-%d-%d.png", i, j)
				if err := w.WriteAttachmentBytes(rel, samplePNG(i, j)); err != nil {
					return err
				}
				msg.Attachments = []model.Attachment{{Type: "image", Path: rel, Mime: "image/png"}}
			}
			if j == 4 {
				// 表情消息：用来验证表情库的扫描与打标链路。
				msg.Kind = model.KindSticker
				msg.Text = ""
				rel := fmt.Sprintf("attachments/stickers/demo-%d.png", i)
				if err := w.WriteAttachmentBytes(rel, samplePNG(i+2, j)); err != nil {
					return err
				}
				msg.Attachments = []model.Attachment{{Type: "sticker", Path: rel, Mime: "image/png"}}
			}
			if j == 1 && i < 2 {
				// 语音：i==0 模拟「本地库保存过转文字」，i==1 只有音频。
				// 两条都要有真正能播放的 MP3，否则演示里点开是坏的。
				msg.Kind = model.KindVoice
				msg.Text = ""
				if mp3 := sampleMP3(); len(mp3) > 0 {
					rel := fmt.Sprintf("attachments/voices/demo-%d.mp3", i)
					if err := w.WriteAttachmentBytes(rel, mp3); err != nil {
						return err
					}
					msg.Attachments = []model.Attachment{{
						Type: "voice", Path: rel, Mime: "audio/mpeg", Duration: 1,
					}}
					if i == 0 {
						msg.VoiceText = "这条语音是合成的静音，用来演示转文字展示与检索。"
					}
				}
			}
			if err := w.WriteMessage(msg); err != nil {
				return err
			}
		}
	}
	_, err = w.Commit()
	return err
}

func buildDingtalk(root string) error {
	target := filepath.Join(root, "dingtalk", "demo_uid")
	w, err := archive.NewWriter(target, archive.Manifest{
		Source: "dingtalk", Account: "demo_uid", DisplayName: "钉钉演示",
		AppVersion: "v3", ToolVersion: "fixture", Full: true,
	})
	if err != nil {
		return err
	}
	now := time.Now()
	sid := "dt_cid_demo"
	if err := w.WriteSession(model.Session{
		ID: sid, Source: "dingtalk", Account: "demo_uid",
		Name: "项目排期群", Type: model.SessionGroup, MemberCount: 8,
		LastAt:   now.Add(-30 * time.Minute),
		LastText: "下周一开始灰度，风险点我列在了文档最后。",
		LastKind: model.KindText,
		Messages: 4,
	}); err != nil {
		return err
	}
	texts := []string{
		"这周的排期我重新整理了一版，重点是把联调提前到周三。",
		"收到，我这边接口文档今天下班前更新完。",
		"设计稿已经同步到共享盘，注意看第三版的空态。",
		"下周一开始灰度，风险点我列在了文档最后。",
	}
	for i, t := range texts {
		m := model.Message{
			ID: fmt.Sprintf("dt-%d", i), Source: "dingtalk", Account: "demo_uid",
			SessionID: sid, Seq: int64(i), SentAt: now.Add(-time.Duration(4-i) * 30 * time.Minute),
			SenderID: "u1001", SenderName: "陈工", Kind: model.KindText, Text: t,
		}
		if i == 2 {
			m.IsSelf = true
			m.SenderName = "我"
		}
		if err := w.WriteMessage(m); err != nil {
			return err
		}
	}
	_, err = w.Commit()
	return err
}

func sampleText(i, j int) string {
	pool := []string{
		"这版的方案我看完了，整体没问题，有两个细节想再确认一下。",
		"可以，你说的是导出目录那块还是索引那块？",
		"两个都有。导出目录最好按账号分开，索引文件我担心体积。",
		"索引可以随时删掉重建，体积不是问题，一次全量大概二十秒。",
		"那没问题了，我明天把测试用例补上。",
		"好，我这边同步更新一下文档里的目录结构说明。",
	}
	return pool[(i+j)%len(pool)]
}

// sampleMP3 生成 1 秒静音 MP3（24kHz 单声道），供演示归档直接播放。
func sampleMP3() []byte {
	var buf bytes.Buffer
	w := lame.NewWriter(&buf)
	w.Encoder.SetInSamplerate(24000)
	w.Encoder.SetOutSamplerate(24000)
	w.Encoder.SetNumChannels(1)
	w.Encoder.SetQuality(5)
	w.Encoder.InitParams()
	// 1 秒 16-bit 单声道静音。
	if _, err := w.Write(make([]byte, 24000*2)); err != nil {
		return nil
	}
	if err := w.Close(); err != nil {
		return nil
	}
	return buf.Bytes()
}

func samplePNG(i, j int) []byte {
	width, height := 320, 200
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	base := color.RGBA{R: uint8(60 + i*30), G: uint8(70 + j*20), B: 180, A: 255}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			shade := uint8(rand.Intn(12))
			img.Set(x, y, color.RGBA{
				R: base.R + shade, G: base.G + shade, B: base.B, A: 255,
			})
		}
	}
	path := filepath.Join(os.TempDir(), "chat-analyze-fixture.png")
	f, err := os.Create(path)
	if err != nil {
		return nil
	}
	defer os.Remove(path)
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return nil
	}
	f.Close()
	data, _ := os.ReadFile(path)
	return data
}

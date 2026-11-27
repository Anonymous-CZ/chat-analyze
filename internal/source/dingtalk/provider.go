package dingtalk

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

var toolVersion = "dev"

// Source 是钉钉适配器。
type Source struct{}

// ID 返回稳定标识。
func (s *Source) ID() string { return "dingtalk" }

// DisplayName 返回界面展示名。
func (s *Source) DisplayName() string { return "钉钉" }

// Discover 列出一个可导出的钉钉账号。
func (s *Source) Discover(ctx context.Context, o source.DiscoverOptions) ([]model.Account, error) {
	info, err := Discover()
	if err != nil {
		return nil, err
	}
	return []model.Account{s.accountOf(info)}, nil
}

func (s *Source) accountOf(info Info) model.Account {
	acc := model.Account{
		Source:      "dingtalk",
		ID:          filepath.Base(info.DataDir),
		DisplayName: "钉钉 " + filepath.Base(info.DataDir),
		DataDir:     info.DataDir,
		Version:     fmt.Sprintf("v%d", info.Version),
		Detected:    time.Now(),
		Available:   info.UID != "",
		Note:        info.Note,
	}
	if acc.Note == "" && info.UID == "" {
		acc.Note = "未识别到数字 UID"
	}
	return acc
}

// Export 解密并导出钉钉归档。
func (s *Source) Export(ctx context.Context, acc model.Account, dst string, o model.ExportOptions, p source.ProgressFunc) (*archive.Manifest, error) {
	if p == nil {
		p = source.Nop
	}
	if acc.DataDir == "" {
		return nil, errors.New("账号缺少数据目录")
	}
	// 会话过滤只有微信实现；这里必须显式拒绝，静默导出整账号会让用户
	// 以为只导了勾选的会话。
	if len(o.Sessions) > 0 {
		return nil, errors.New("钉钉暂不支持按会话导出，请整账号导出")
	}

	info, err := buildInfo(acc.DataDir)
	if err != nil {
		return nil, err
	}

	p(model.Progress{Phase: "keys", Message: "正在推导钉钉数据库密钥"})
	key, err := ResolveKey(info)
	if err != nil {
		return nil, err
	}

	p(model.Progress{Phase: "decrypt", Message: "正在解密钉钉数据库"})
	tmp, err := os.MkdirTemp("", "chat-analyze-dingtalk-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	decrypted := filepath.Join(tmp, "dingtalk.db")
	if err := DecryptDatabase(info.DBPath, decrypted, key); err != nil {
		return nil, err
	}

	rd, err := Open(decrypted, acc.ID, info.UID)
	if err != nil {
		return nil, err
	}
	defer rd.Close()

	target := filepath.Join(dst, "dingtalk", safeName(acc.ID))
	w, err := archive.NewWriter(target, archive.Manifest{
		Source:      "dingtalk",
		Account:     acc.ID,
		DisplayName: acc.DisplayName,
		AppVersion:  acc.Version,
		ToolVersion: toolVersion,
		SelfUID:     info.UID,
		ExportedAt:  time.Now(),
		Full:        true,
		Extra:       map[string]string{"dingtalk:format": fmt.Sprintf("v%d", info.Version)},
	})
	if err != nil {
		return nil, err
	}

	sessions, err := rd.Conversations()
	if err != nil {
		w.Abort()
		return nil, fmt.Errorf("读取钉钉会话失败: %w", err)
	}
	for _, ses := range sessions {
		if err := w.WriteSession(ses); err != nil {
			w.Abort()
			return nil, err
		}
	}

	svc := media.NewService(o.FFmpegPath, media.ImageKey{})
	svc.DeferImages = o.DeferImages
	total := len(sessions)
	for i, ses := range sessions {
		if err := ctx.Err(); err != nil {
			w.Abort()
			return nil, err
		}
		p(model.Progress{Phase: "parse", Current: i + 1, Total: total, Message: ses.Name})

		err := rd.Messages(ses.ID, func(m model.Message) error {
			s.attachMedia(w, svc, &m)
			return w.WriteMessage(m)
		})
		if err != nil {
			p(model.Progress{Phase: "parse", Current: i + 1, Total: total, Message: ses.Name, Err: err.Error()})
		}
	}

	p(model.Progress{Phase: "done", Current: total, Total: total, Message: "导出完成"})
	final, err := w.Commit()
	if err != nil {
		return nil, err
	}
	return &final, nil
}

func (s *Source) attachMedia(w *archive.Writer, svc *media.Service, m *model.Message) {
	if len(m.Attachments) == 0 {
		return
	}
	out := make([]model.Attachment, 0, len(m.Attachments))
	for _, a := range m.Attachments {
		// 钉钉给的是本机绝对路径，直接读取；归档内路径由 media 按内容哈希生成。
		att, err := svc.Store(w, a.Path, a.Type)
		if err != nil && att.Path == "" {
			// 本地没有文件但消息里带着 CDN 地址：保留一条「只有地址」的占位附件，
			// 表情库会读不到文件、转而按 URL 下载。
			//
			// Path 必须给一个合法的相对路径（归档格式要求），但它不对应真实文件；
			// remote/ 前缀与真实附件目录分开，不会互相干扰。
			if a.URL != "" {
				sum := md5.Sum([]byte(a.URL))
				out = append(out, model.Attachment{
					Type:     a.Type,
					Path:     "remote/" + hex.EncodeToString(sum[:8]) + ".url",
					URL:      a.URL,
					FileName: a.FileName,
				})
			}
			continue
		}
		att.URL = a.URL
		att.FileName = a.FileName
		out = append(out, att)
	}
	m.Attachments = out
}

// Diagnose 输出钉钉环境自检。
func (s *Source) Diagnose(ctx context.Context) []source.Check {
	info, err := Discover()
	if err != nil {
		return []source.Check{{
			Name: "钉钉数据目录", Status: source.StatusSkip,
			Detail: err.Error(),
			Hint:   "未使用钉钉可忽略；如需导出请先登录 PC 钉钉",
		}}
	}

	checks := []source.Check{{
		Name: "钉钉数据目录", Status: source.StatusOK,
		Detail: fmt.Sprintf("%s（v%d）", info.DataDir, info.Version),
	}}

	saltStatus := source.StatusOK
	saltDetail := "已读取"
	if info.Version >= 3 && info.Salt == "" {
		saltStatus = source.StatusFail
		saltDetail = "缺少 salt"
	}
	checks = append(checks, source.Check{
		Name: "V3 salt", Status: saltStatus, Detail: saltDetail,
		Hint: "salt 来自数据目录下的 user_config（base64 JSON）",
	})

	uidStatus := source.StatusOK
	uidDetail := info.UID
	uidHint := ""
	if info.UID == "" {
		uidStatus = source.StatusFail
		uidDetail = "未识别"
		uidHint = "设置环境变量 DINGTALK_UID 为 9-10 位数字的用户 ID"
	}
	checks = append(checks, source.Check{Name: "数字 UID", Status: uidStatus, Detail: uidDetail, Hint: uidHint})

	keyStatus := source.StatusOK
	keyDetail := "校验通过"
	if _, err := ResolveKey(info); err != nil {
		keyStatus = source.StatusFail
		keyDetail = err.Error()
	}
	checks = append(checks, source.Check{Name: "数据库密钥", Status: keyStatus, Detail: keyDetail})
	return checks
}

func safeName(s string) string {
	bad := `<>:"/\|?*`
	out := strings.Map(func(r rune) rune {
		if strings.ContainsRune(bad, r) || r < 32 {
			return '_'
		}
		return r
	}, s)
	return strings.Trim(out, ". ")
}

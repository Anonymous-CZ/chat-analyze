// Package ai 是 AI 分析层：模型配置、OpenAI 兼容客户端、上下文构建与工具循环。
//
// 与源项目的差异：
//   - 配置存储从 %LOCALAPPDATA%\wdb 改为 %LOCALAPPDATA%\chat-analyze，entropy 独立；
//   - 只有一个 OpenAI 兼容客户端，本地模型（Ollama / LM Studio）走同一套协议；
//   - 工具循环的工具集只依赖索引查询接口，不依赖任何来源包。
package ai

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chenz/chat-analyze/internal/platform"
)

// Model 是一个模型配置，APIKey 以 DPAPI 密文落盘。
type Model struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"baseUrl"`
	Model         string `json:"model"`
	APIKeyEnc     string `json:"apiKeyEnc,omitempty"`
	ContextWindow int    `json:"contextWindow"`
	Reasoning     string `json:"reasoning,omitempty"`
	// RPM 是每分钟请求上限（0 = 不限）。服务商普遍按 RPM/TPM 限流，
	// 深度检索一次分析会连发好几次请求，不限速很容易撞 429。
	RPM int `json:"rpm,omitempty"`
	// SupportsTools 是 function calling 能力探测结论：空=未探测 / yes / no。
	// 「深度检索」模式依赖它，避免对不支持的模型发 tools 参数直接 400。
	SupportsTools string    `json:"supportsTools,omitempty"`
	ToolProbeAt   string    `json:"toolProbeAt,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// ModelView 是对外暴露的模型信息（绝不包含明文 Key）。
type ModelView struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"baseUrl"`
	Model         string `json:"model"`
	ContextWindow int    `json:"contextWindow"`
	Reasoning     string `json:"reasoning,omitempty"`
	RPM           int    `json:"rpm,omitempty"`
	SupportsTools string `json:"supportsTools,omitempty"`
	ToolProbeAt   string `json:"toolProbeAt,omitempty"`
	HasKey        bool   `json:"hasKey"`
	// KeyHint 只暴露末 4 位，便于用户确认用的是哪把 Key。
	KeyHint string `json:"keyHint,omitempty"`
}

func (m Model) view(keyHint string) ModelView {
	return ModelView{
		ID: m.ID, Name: m.Name, BaseURL: m.BaseURL, Model: m.Model,
		ContextWindow: m.ContextWindow, Reasoning: m.Reasoning, RPM: m.RPM,
		SupportsTools: m.SupportsTools, ToolProbeAt: m.ToolProbeAt,
		HasKey: m.APIKeyEnc != "", KeyHint: keyHint,
	}
}

// Store 是模型配置的持久化容器。
type Store struct {
	path string
	mu   sync.RWMutex
	list []Model

	// 每个模型一个限速器，跨请求累积节流状态。
	limitMu  sync.Mutex
	limiters map[string]*limiter
}

var aiEntropy = []byte("chat-analyze/ai/v1")

// DefaultStorePath %LOCALAPPDATA%\chat-analyze\ai.json
func DefaultStorePath() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "chat-analyze", "ai.json")
	}
	return "ai.json"
}

// NewStore 加载（或初始化）模型配置。
func NewStore(path string) (*Store, error) {
	if path == "" {
		path = DefaultStorePath()
	}
	s := &Store{path: path, limiters: map[string]*limiter{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var list []Model
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("模型配置损坏: %w", err)
	}
	s.list = list
	return nil
}

func (s *Store) save() error {
	if dir := filepath.Dir(s.path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(s.list, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Models 返回全部模型（已脱敏）。
func (s *Store) Models() []ModelView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ModelView, 0, len(s.list))
	for _, m := range s.list {
		out = append(out, m.view(s.keyHint(m)))
	}
	return out
}

// keyHint 只暴露 Key 末 4 位，便于用户确认用的是哪一把。
// 解密失败（换了 Windows 账户）时返回空，不影响列表展示。
func (s *Store) keyHint(m Model) string {
	k, err := s.APIKey(m)
	if err != nil || len(k) < 4 {
		return ""
	}
	return "••••" + k[len(k)-4:]
}

// SetToolProbe 记录一次工具调用能力探测的结论（仅 yes / no 落库）。
func (s *Store) SetToolProbe(id, verdict, at string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			s.list[i].SupportsTools = verdict
			s.list[i].ToolProbeAt = at
			return s.save()
		}
	}
	return fmt.Errorf("模型不存在: %s", id)
}

// Get 返回模型配置副本。
func (s *Store) Get(id string) (Model, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, m := range s.list {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// Upsert 新增或更新模型。apiKey 为空时保留原 Key。
func (s *Store) Upsert(in Model, apiKey string) (ModelView, error) {
	if strings.TrimSpace(in.BaseURL) == "" || strings.TrimSpace(in.Model) == "" {
		return ModelView{}, errors.New("BaseURL 与模型名不能为空")
	}
	// 0 表示未知，按默认预算处理；负数当 0，避免前端传 -1 污染配置。
	if in.ContextWindow < 0 {
		in.ContextWindow = 0
	}
	if in.RPM < 0 {
		in.RPM = 0
	}
	in.BaseURL = normalizeBaseURL(in.BaseURL)
	in.Reasoning = normalizeReasoning(in.Reasoning)
	in.UpdatedAt = time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if in.ID == "" {
		in.ID = "m_" + randomHex(6)
	}
	if strings.TrimSpace(apiKey) != "" {
		enc, err := platform.Protect([]byte(apiKey), aiEntropy)
		if err != nil {
			return ModelView{}, fmt.Errorf("API Key 加密失败: %w", err)
		}
		in.APIKeyEnc = base64.StdEncoding.EncodeToString(enc)
	}

	for i := range s.list {
		if s.list[i].ID == in.ID {
			if in.APIKeyEnc == "" {
				in.APIKeyEnc = s.list[i].APIKeyEnc
			}
			if in.Name == "" {
				in.Name = s.list[i].Name
			}
			// 探测结论不是用户填的表单字段，编辑配置时不能丢。
			if in.SupportsTools == "" {
				in.SupportsTools = s.list[i].SupportsTools
				in.ToolProbeAt = s.list[i].ToolProbeAt
			}
			s.list[i] = in
			return in.view(s.keyHint(in)), s.save()
		}
	}
	if in.Name == "" {
		in.Name = in.Model
	}
	s.list = append(s.list, in)
	return in.view(s.keyHint(in)), s.save()
}

// Delete 删除模型。
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.list[:0]
	found := false
	for _, m := range s.list {
		if m.ID == id {
			found = true
			continue
		}
		out = append(out, m)
	}
	if !found {
		return fmt.Errorf("模型不存在: %s", id)
	}
	s.list = out
	return s.save()
}

// APIKey 解密出明文 Key，仅供发起请求时使用。
func (s *Store) APIKey(m Model) (string, error) {
	if m.APIKeyEnc == "" {
		return "", errors.New("该模型还没有配置 API Key")
	}
	blob, err := base64.StdEncoding.DecodeString(m.APIKeyEnc)
	if err != nil {
		return "", err
	}
	plain, err := platform.Unprotect(blob, aiEntropy)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// normalizeReasoning 只接受各家文档通用的三档，其余按「不传」处理，
// 避免不认 reasoning_effort 的服务商直接 400。
func normalizeReasoning(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low":
		return "low"
	case "medium":
		return "medium"
	case "high":
		return "high"
	}
	return ""
}

// normalizeBaseURL 去掉结尾斜杠，并在用户漏写协议时补 https。
func normalizeBaseURL(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "https://" + s
	}
	return s
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

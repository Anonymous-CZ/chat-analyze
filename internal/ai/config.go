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
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	BaseURL       string    `json:"baseUrl"`
	Model         string    `json:"model"`
	APIKeyEnc     string    `json:"apiKeyEnc,omitempty"`
	ContextWindow int       `json:"contextWindow"`
	Reasoning     string    `json:"reasoning,omitempty"`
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
	HasKey        bool   `json:"hasKey"`
}

func (m Model) view() ModelView {
	return ModelView{
		ID: m.ID, Name: m.Name, BaseURL: m.BaseURL, Model: m.Model,
		ContextWindow: m.ContextWindow, Reasoning: m.Reasoning, HasKey: m.APIKeyEnc != "",
	}
}

// Store 是模型配置的持久化容器。
type Store struct {
	path string
	mu   sync.RWMutex
	list []Model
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
	s := &Store{path: path}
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
		out = append(out, m.view())
	}
	return out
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
	if in.ContextWindow <= 0 {
		in.ContextWindow = 32000
	}
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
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
			s.list[i] = in
			return in.view(), s.save()
		}
	}
	if in.Name == "" {
		in.Name = in.Model
	}
	s.list = append(s.list, in)
	return in.view(), s.save()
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

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

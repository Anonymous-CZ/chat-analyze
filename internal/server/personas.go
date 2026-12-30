package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/index"
)

type personaCard struct {
	ID      string             `json:"id"`
	Version int                `json:"version"`
	Name    string             `json:"name"`
	Model   string             `json:"model"`
	Scope   index.PersonaScope `json:"scope"`
	Notes   index.PersonaNotes `json:"notes"`
	Stats   index.PersonaStats `json:"stats"`
}

func (s *Server) previewPersona(r *http.Request, scope index.PersonaScope) (index.PersonaPreview, error) {
	for _, v := range []string{scope.Source, scope.Account} {
		if !filepath.IsLocal(v) || v == "." || strings.ContainsAny(v, "/\\:") {
			return index.PersonaPreview{}, fmt.Errorf("请指定单一归档账号")
		}
	}
	rd, err := archive.Open(filepath.Join(s.svc.Info().DataRoot, scope.Source, scope.Account))
	if err != nil {
		return index.PersonaPreview{}, fmt.Errorf("无法核实本地账号归档")
	}
	m := rd.Manifest()
	if m.Source != scope.Source || m.Account != scope.Account {
		return index.PersonaPreview{}, fmt.Errorf("归档身份不匹配")
	}
	return s.svc.Index().PersonaPreview(r.Context(), scope, m.SelfUID)
}

// Store only reviewed fields, coverage and exclusion keys outside the original archives.
func writePersonas(path string, cards []personaCard) error {
	return writeLocalJSON(path, cards)
}

func writeLocalJSON(path string, cards any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".personas-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(cards)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (s *Server) handlePersonas(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Action string      `json:"action"`
		Card   personaCard `json:"card"`
	}
	if r.Method == http.MethodPost {
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if media != "application/json" || err != nil || json.Unmarshal(body, &req) != nil {
			writeError(w, 400, "资料请求格式错误")
			return
		}
		if req.Action == "preview" || req.Action == "save" {
			p, err := s.previewPersona(r, req.Card.Scope)
			if err != nil {
				writeError(w, 400, err.Error())
				return
			}
			if req.Action == "preview" {
				writeJSON(w, 200, p)
				return
			}
			if p.Stats.Count < 5 || req.Card.Stats.Fingerprint != p.Stats.Fingerprint {
				writeError(w, 409, "样本不足或内容已变化，请重新预览")
				return
			}
			req.Card.Stats = p.Stats
		}
	}
	s.personaMu.Lock()
	defer s.personaMu.Unlock()
	path := filepath.Join(s.svc.Info().DataRoot, ".personas.json")
	cards := []personaCard{}
	data, err := os.ReadFile(path)
	if !errors.Is(err, os.ErrNotExist) && (err != nil || json.Unmarshal(data, &cards) != nil || cards == nil) {
		writeError(w, 500, "无法读取本地资料卡，未覆盖原文件")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, cards)
		return
	}
	c := req.Card
	pos := -1
	for i, v := range cards {
		if v.ID == c.ID {
			pos = i
			break
		}
	}
	if c.ID != "" && (pos < 0 || cards[pos].Version != c.Version) {
		writeError(w, 409, "资料卡已变更，请刷新后再试")
		return
	}
	if s.personaBusy[c.ID] {
		writeError(w, 409, "对话进行中，请先停止生成")
		return
	}
	switch req.Action {
	case "delete":
		if pos < 0 {
			writeError(w, 400, "未指定资料卡")
			return
		}
		if err := s.removePersonaChat(c.ID); err != nil {
			writeError(w, 500, "无法删除本地对话")
			return
		}
		cards = append(cards[:pos], cards[pos+1:]...)
	case "save", "edit":
		c.Name = strings.TrimSpace(c.Name)
		if c.Name == "" || len(c.Name) > 240 {
			writeError(w, 400, "请填写简短名称")
			return
		}
		if req.Action == "edit" {
			if pos < 0 {
				writeError(w, 400, "未指定资料卡")
				return
			}
			c.Scope, c.Stats = cards[pos].Scope, cards[pos].Stats
		}
		if pos < 0 {
			var id [16]byte
			if _, err := rand.Read(id[:]); err != nil {
				writeError(w, 500, "无法创建角色编号")
				return
			}
			c.ID = hex.EncodeToString(id[:])
			c.Version = 1
			cards = append(cards, c)
		} else {
			old := cards[pos].Scope
			if old.Account != c.Scope.Account || old.Source != c.Scope.Source || old.Start != c.Scope.Start || old.End != c.Scope.End || old.Timezone != c.Scope.Timezone {
				writeError(w, 400, "改变身份或时期请新建角色")
				return
			}
			c.Version++
			cards[pos] = c
		}
	default:
		writeError(w, 400, "未知资料操作")
		return
	}
	if err := writePersonas(path, cards); err != nil {
		writeError(w, 500, "无法保存本地资料卡")
		return
	}
	writeJSON(w, 200, cards)
}

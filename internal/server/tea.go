package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chenz/chat-analyze/internal/ai"
	"github.com/chenz/chat-analyze/internal/index"
)

const teaInstruction = personaInstruction + " 你在时光茶话会中只扮演当前时期的自己，只发言一次。群内交流包括其他时期的模拟发言，是此刻才听到的消息，绝不能作为自己的历史事实。不要扮演其他成员或安排下一位发言。"

type teaMember struct {
	ID    string `json:"id"`
	Model string `json:"model"`
}
type teaReply struct {
	ID       string                `json:"id"`
	Name     string                `json:"name"`
	Start    string                `json:"start"`
	End      string                `json:"end"`
	Version  int                   `json:"version"`
	At       string                `json:"at"`
	Answer   string                `json:"answer"`
	Provider string                `json:"provider"`
	Evidence []index.PersonaSample `json:"evidence"`
}
type teaRound struct {
	Question string     `json:"question"`
	At       string     `json:"at"`
	Queue    []string   `json:"queue"`
	Replies  []teaReply `json:"replies"`
	Stopped  bool       `json:"stopped"`
}

func (r teaRound) active() bool { return !r.Stopped && len(r.Replies) < len(r.Queue) }

type teaRoom struct {
	ID       string      `json:"id"`
	Revision int         `json:"revision"`
	Topic    string      `json:"topic"`
	Members  []teaMember `json:"members"`
	Rounds   []teaRound  `json:"rounds"`
}
type teaRequest struct {
	Action   string      `json:"action"`
	ID       string      `json:"id"`
	Revision int         `json:"revision"`
	Topic    string      `json:"topic"`
	Members  []teaMember `json:"members"`
	Question string      `json:"question"`
	Target   string      `json:"target"`
	All      bool        `json:"all"`
	Quotes   bool        `json:"quotes"`
	Discuss  bool        `json:"discuss"`
	Retry    string      `json:"retry"`
	Ticket   string      `json:"ticket"`
}
type teaPlan struct {
	chatPlan
	ID       string `json:"id"`
	Revision int    `json:"revision"`
}

func teaNonce() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

func (s *Server) teaPath(id string) string {
	return filepath.Join(s.svc.Info().DataRoot, ".tea-"+id+".json")
}
func (s *Server) teaCards() (map[string]personaCard, error) {
	s.personaMu.Lock()
	defer s.personaMu.Unlock()
	cards := map[string]personaCard{}
	data, err := os.ReadFile(filepath.Join(s.svc.Info().DataRoot, ".personas.json"))
	if os.IsNotExist(err) {
		return cards, nil
	}
	var all []personaCard
	if err != nil || json.Unmarshal(data, &all) != nil {
		return nil, errors.New("无法读取资料卡")
	}
	for _, c := range all {
		cards[c.ID] = c
	}
	return cards, nil
}
func (room teaRoom) member(id string) teaMember {
	for _, m := range room.Members {
		if m.ID == id {
			return m
		}
	}
	return teaMember{}
}
func (room teaRoom) active() bool {
	return len(room.Rounds) > 0 && room.Rounds[len(room.Rounds)-1].active()
}

func (room *teaRoom) change(req teaRequest, cards map[string]personaCard) error {
	if req.Action == "stop" && room.active() {
		room.Rounds[len(room.Rounds)-1].Stopped = true
		return nil
	}
	if room.active() {
		return errors.New("请先完成或结束本轮")
	}
	switch req.Action {
	case "create", "members":
		if req.Action == "create" {
			room.Topic = strings.TrimSpace(req.Topic)
			if room.Topic == "" || utf8.RuneCountInString(room.Topic) > 100 {
				return errors.New("请填写 1 至 100 字的主题")
			}
		}
		if len(req.Members) < 2 || len(req.Members) > 6 {
			return errors.New("请选择 2 至 6 位人物")
		}
		periods := map[string]bool{}
		for _, m := range req.Members {
			c, ok := cards[m.ID]
			if !ok || m.Model == "" {
				return errors.New("请选择有效人物和模型")
			}
			period := c.Scope.Start + "/" + c.Scope.End
			if periods[period] {
				return errors.New("同一时期请只选一位人物")
			}
			periods[period] = true
		}
		room.Members = req.Members
	case "start":
		question := strings.TrimSpace(req.Question)
		if question == "" || utf8.RuneCountInString(question) > 600 {
			return errors.New("请输入 1 至 600 字")
		}
		round := teaRound{Question: question, At: time.Now().UTC().Format(time.RFC3339Nano), Replies: []teaReply{}}
		for _, m := range room.Members {
			if req.Target != "" && req.Target != m.ID {
				continue
			}
			if _, ok := cards[m.ID]; !ok {
				return errors.New("人物已删除，请调整成员")
			}
			round.Queue = append(round.Queue, m.ID)
		}
		if len(round.Queue) == 0 {
			return errors.New("指定人物不在本桌")
		}
		room.Rounds = append(room.Rounds, round)
	default:
		return errors.New("当前无法执行此操作")
	}
	return nil
}

// Retrying a reply can only see the discussion that preceded its round.
func (room teaRoom) speakers(req teaRequest) (int, []string, error) {
	if req.Retry != "" {
		for i, r := range room.Rounds {
			for _, a := range r.Replies {
				if a.At == req.Retry && room.member(a.ID).ID != "" {
					return i, []string{a.ID}, nil
				}
			}
		}
		return 0, nil, errors.New("找不到原发言或人物已退出")
	}
	if !room.active() {
		return 0, nil, errors.New("没有待发言人物")
	}
	i := len(room.Rounds) - 1
	r := room.Rounds[i]
	ids := r.Queue[len(r.Replies):]
	if !req.All {
		ids = ids[:1]
	}
	return i, ids, nil
}

func teaPrompt(room teaRoom, i int, c personaCard, m ai.Model, discuss bool, hits []index.PersonaSample) (chatPlan, error) {
	base, err := buildChatPlan(m, c, chatRequest{Question: room.Rounds[i].Question}, nil, hits)
	if err != nil {
		return base, err
	}
	// Freeze context at round start. No unreviewed replies can enter a later request.
	data := struct {
		Topic      string          `json:"圆桌主题"`
		Self       json.RawMessage `json:"当前角色"`
		Discussion []string        `json:"群内新交流,omitempty"`
	}{Topic: masked(room.Topic, 100), Self: json.RawMessage(base.Payload)}
	budget := ai.ContextBudget(4000, m.ContextWindow) - utf8.RuneCountInString(teaInstruction)
	encode := func() bool {
		b, _ := json.Marshal(data)
		if utf8.RuneCount(b) > budget {
			return false
		}
		base.Payload = string(b)
		base.Context = len(data.Discussion)
		return true
	}
	if !encode() {
		return base, errors.New("模型上下文不足，请缩短问题或关闭摘录")
	}
	if discuss {
		for j := i - 1; j >= 0 && j >= i-3 && base.Context < 6; j-- {
			r := room.Rounds[j]
			block := []string{"现在的我 · " + masked(r.Question, 160)}
			for _, a := range r.Replies {
				if len(a.Evidence) > 0 || room.member(a.ID).ID == "" {
					continue
				}
				block = append(block, a.Start+" 至 "+a.End+" 的模拟回答 · "+masked(a.Answer, 180))
			}
			data.Discussion = append(block[:min(len(block), 7-base.Context)], data.Discussion...)
			if !encode() {
				break
			}
		}
	}
	return base, nil
}

func (s *Server) teaPlanFor(r *http.Request, room teaRoom, i int, c personaCard, req teaRequest, revision int) (teaPlan, ai.Model, [32]byte, error) {
	var p teaPlan
	var digest [32]byte
	m, ok := s.svc.Assistant().Store().Get(room.member(c.ID).Model)
	if c.ID == "" || !ok {
		return p, m, digest, errors.New("人物或模型不可用，请结束本轮并调整成员")
	}
	var hits []index.PersonaSample
	if req.Quotes {
		preview, err := s.previewPersona(r, c.Scope)
		if err != nil || preview.Stats.Fingerprint != c.Stats.Fingerprint {
			return p, m, digest, errors.New("样本无法核对，请关闭摘录或重建资料卡")
		}
		hits = preview.RelatedSamples(room.Rounds[i].Question)
	}
	plan, err := teaPrompt(room, i, c, m, req.Discuss, hits)
	if err != nil {
		return p, m, digest, err
	}
	p = teaPlan{plan, c.ID, revision}
	raw, _ := json.Marshal([]any{p, m, room.ID, c.Version, req.Retry, req.Quotes, req.Discuss})
	return p, m, sha256.Sum256(raw), nil
}

func (s *Server) readTea(id string) (teaRoom, error) {
	var room teaRoom
	b, err := os.ReadFile(s.teaPath(id))
	if err != nil || json.Unmarshal(b, &room) != nil || room.ID != id {
		return room, errors.New("茶话会已删除或无法读取")
	}
	return room, nil
}

func (s *Server) handleTea(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req teaRequest
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req) != nil {
		writeError(w, 400, "请求格式错误")
		return
	}
	if req.Action == "list" {
		files, err := os.ReadDir(s.svc.Info().DataRoot)
		if err != nil {
			writeError(w, 500, "无法读取茶话会目录")
			return
		}
		list := []teaRoom{}
		for _, f := range files {
			id := strings.TrimSuffix(strings.TrimPrefix(f.Name(), ".tea-"), ".json")
			if !personaID.MatchString(id) || f.Name() != ".tea-"+id+".json" {
				continue
			}
			room, err := s.readTea(id)
			if err != nil {
				writeError(w, 500, err.Error())
				return
			}
			room.Rounds = nil
			list = append(list, room)
		}
		writeJSON(w, 200, list)
		return
	}
	if req.Action == "create" {
		id, err := teaNonce()
		if err != nil {
			writeError(w, 500, "无法创建茶话会")
			return
		}
		req.ID = id
	}
	if !personaID.MatchString(req.ID) {
		writeError(w, 400, "茶话会编号无效")
		return
	}
	key := "tea:" + req.ID
	if req.Action != "get" {
		if !s.reserveChat(key) {
			writeError(w, 409, "正在发言，请稍后刷新")
			return
		}
		defer s.releaseChat(key)
	}
	room := teaRoom{ID: req.ID, Rounds: []teaRound{}}
	if req.Action != "create" {
		var err error
		room, err = s.readTea(req.ID)
		if err != nil {
			writeError(w, 404, err.Error())
			return
		}
		if req.Action == "get" {
			writeJSON(w, 200, room)
			return
		}
		if req.Revision != room.Revision {
			writeError(w, 409, "茶话会已更新，请刷新后重试")
			return
		}
	}
	if req.Action == "delete" {
		if err := os.Remove(s.teaPath(req.ID)); err != nil {
			writeError(w, 500, "删除茶话会失败")
			return
		}
		s.clearTeaTickets(key)
		writeJSON(w, 200, true)
		return
	}
	if req.Action == "send" {
		if !personaID.MatchString(req.Target) || !s.reserveChat(req.Target) {
			writeError(w, 409, "当前角色忙碌")
			return
		}
		defer s.releaseChat(req.Target)
	}
	cards, err := s.teaCards()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	if req.Action != "prepare" && req.Action != "send" {
		if err = room.change(req, cards); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		room.Revision++
		if writeLocalJSON(s.teaPath(room.ID), room) != nil {
			writeError(w, 500, "无法保存茶话会")
			return
		}
		s.clearTeaTickets(key)
		writeJSON(w, 200, room)
		return
	}
	i, ids, err := room.speakers(req)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	if req.Action == "prepare" {
		s.clearTeaTickets(key)
		plans := []teaPlan{}
		for offset, id := range ids {
			p, _, digest, err := s.teaPlanFor(r, room, i, cards[id], req, room.Revision+offset)
			if err != nil {
				writeError(w, 400, err.Error())
				return
			}
			p.Ticket, err = teaNonce()
			if err != nil {
				writeError(w, 500, "无法生成确认")
				return
			}
			s.personaMu.Lock()
			if s.personaTickets == nil {
				s.personaTickets = map[string]chatTicket{}
			}
			s.personaTickets[key+":"+id] = chatTicket{p.Ticket, digest, time.Now().Add(5 * time.Minute)}
			s.personaMu.Unlock()
			plans = append(plans, p)
		}
		writeJSON(w, 200, plans)
		return
	}
	if ids[0] != req.Target {
		writeError(w, 409, "发言顺序不匹配")
		return
	}
	c := cards[req.Target]
	p, m, digest, err := s.teaPlanFor(r, room, i, c, req, room.Revision)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	ticketKey := key + ":" + req.Target
	s.personaMu.Lock()
	ticket, ok := s.personaTickets[ticketKey]
	if ok && ticket.nonce == req.Ticket {
		delete(s.personaTickets, ticketKey)
	}
	s.personaMu.Unlock()
	if !ok || ticket.nonce != req.Ticket || ticket.digest != digest || time.Now().After(ticket.expires) {
		writeError(w, 409, "发送内容已变化或确认过期，请重新预览")
		return
	}
	client, err := s.personaClient(m)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	s.streamRole(w, r, client, m.ID, teaInstruction, p.Payload, func(answer string) error {
		reply := teaReply{ID: c.ID, Name: c.Name, Start: c.Scope.Start, End: c.Scope.End, Version: c.Version, At: time.Now().UTC().Format(time.RFC3339Nano), Answer: answer, Provider: p.Provider, Evidence: p.Evidence}
		round := &room.Rounds[i]
		if req.Retry == "" {
			round.Replies = append(round.Replies, reply)
		} else {
			for j, a := range round.Replies {
				if a.At == req.Retry {
					round.Replies[j] = reply
					break
				}
			}
		}
		room.Revision++
		return writeLocalJSON(s.teaPath(room.ID), room)
	})
}

func (s *Server) clearTeaTickets(key string) {
	s.personaMu.Lock()
	defer s.personaMu.Unlock()
	for k := range s.personaTickets {
		if strings.HasPrefix(k, key+":") {
			delete(s.personaTickets, k)
		}
	}
}

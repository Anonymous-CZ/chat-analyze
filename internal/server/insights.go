package server

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/chenz/chat-analyze/internal/index"
)

func (s *Server) handleInsights(w http.ResponseWriter, r *http.Request) {
	// URL.Query 会忽略编码错误，不能允许筛选条件被静默丢弃。
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无法解析分析范围")
		return
	}
	for _, values := range q {
		if len(values) > 1 {
			writeError(w, http.StatusBadRequest, "请勿重复指定分析范围")
			return
		}
	}
	o := index.InsightsOptions{
		Scope: q.Get("scope"), Source: q.Get("source"), Account: q.Get("account"),
		SessionID: q.Get("session"), Timezone: q.Get("timezone"),
	}
	for key, dest := range map[string]*int64{"from": &o.From, "to": &o.To} {
		if q.Has(key) {
			n, err := strconv.ParseInt(q.Get(key), 10, 64)
			if err != nil {
				writeError(w, http.StatusBadRequest, key+" 必须是毫秒时间戳")
				return
			}
			*dest = n
		}
	}
	var result any
	switch r.URL.Path {
	case "/api/insights/day":
		result, err = s.svc.Index().DayTargets(r.Context(), o, q.Get("date"))
	case "/api/insights/footprint/changes":
		result, err = s.svc.Index().FootprintChanges(r.Context(), o)
	case "/api/insights/footprint/time":
		result, err = s.svc.Index().FootprintTime(r.Context(), o)
	case "/api/insights/footprint":
		result, err = s.svc.Index().Footprint(r.Context(), o)
	case "/api/insights/topics":
		result, err = s.svc.Index().Topics(r.Context(), o)
	case "/api/insights/topics/messages":
		var member *index.MemberIdentity
		if q.Has("memberSource") {
			member = &index.MemberIdentity{
				Source: q.Get("memberSource"), Account: q.Get("memberAccount"),
				Sender: q.Get("sender"), Self: q.Get("self") == "1",
			}
		}
		result, err = s.svc.Index().TopicHits(r.Context(), o, q.Get("word"), member)
	case "/api/insights/time":
		result, err = s.svc.Index().TimeStats(r.Context(), o)
	case "/api/insights/types":
		result, err = s.svc.Index().TypeStats(r.Context(), o)
	case "/api/insights/journey":
		result, err = s.svc.Index().Journey(r.Context(), o)
	case "/api/insights/relationship":
		result, err = s.svc.Index().Relationship(r.Context(), o)
	default:
		result, err = s.svc.Index().Insights(r.Context(), o)
	}
	if errors.Is(err, index.ErrInvalidInsights) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

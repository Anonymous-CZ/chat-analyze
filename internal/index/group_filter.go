package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// 配置和人工决定独立于可重建的信号表。任何决定都只作用于真实账号下的群 ID。
const groupSchema = `
CREATE TABLE IF NOT EXISTS group_config (
 id INTEGER PRIMARY KEY CHECK(id=1), automatic INTEGER NOT NULL, include_hidden INTEGER NOT NULL
);
INSERT OR IGNORE INTO group_config VALUES(1,1,0);
CREATE TABLE IF NOT EXISTS group_choice (
 source TEXT, account TEXT, session_id TEXT, choice TEXT NOT NULL,
 PRIMARY KEY(source,account,session_id)
);
CREATE TABLE IF NOT EXISTS group_scan (
 source TEXT, account TEXT, version TEXT NOT NULL, PRIMARY KEY(source,account)
);
CREATE TABLE IF NOT EXISTS group_signal (
 source TEXT, account TEXT, session_id TEXT, matched INTEGER NOT NULL, evidence TEXT NOT NULL,
 hidden INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(source,account,session_id)
);
CREATE INDEX IF NOT EXISTS hidden_groups ON group_signal(source,account,session_id) WHERE hidden=1;
`

type GroupEvidence struct {
	Real      int    `json:"real"`
	Self      int    `json:"self"`
	LastSelf  int64  `json:"lastSelf"`
	Reliable  bool   `json:"reliable"`
	Sample    int    `json:"sample"`
	Days      int    `json:"days"`
	Promo     int    `json:"promo"`
	PromoDays int    `json:"promoDays"`
	Repeats   int    `json:"repeats"`
	Notices   int    `json:"notices"`
	Reason    string `json:"reason"`
}

var promoURL = regexp.MustCompile(`(?i)https?://[^\s]+`)
var offer = regexp.MustCompile(`优惠券|满减|折扣|秒杀|抢购|特价|促销|限时购|团购价|到手价|会员价|券后|半价|买一送一|第二件|红包雨|满[0-9]+减|[0-9]+折`)
var action = regexp.MustCompile(`领券|抢券|领取|下单|扫码|点击|购买|加购|手慢无|立减|直降|包邮|链接|小程序|[¥￥]|[0-9]元|https?://`)
var notice = regexp.MustCompile(`重要通知|安全提醒|反诈|谨防|切勿|停课|停水|停电|紧急通知|家长|班主任|作业|考勤|会议通知|值班|报销|防骗|禁止发布|不要点击|请勿`)

// 模板只在当前群的有限样本内使用，持久化时只保留计数。
func adTemplate(text string) string {
	if !offer.MatchString(text) || !action.MatchString(text) {
		return ""
	}
	var b strings.Builder
	for _, r := range promoURL.ReplaceAllString(text, "链接") {
		if unicode.IsLetter(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	if utf8.RuneCountInString(b.String()) < 6 {
		return ""
	}
	return b.String()
}

func (e *GroupEvidence) classify(last int64) bool {
	switch {
	case !e.Reliable:
		e.Reason = "本人身份或发送方信息不足"
	case e.Sample < 100 || e.Days < 5:
		e.Reason = "样本不足 100 条或活跃不足 5 天"
	case e.Self > 3 || e.Self*200 > e.Real:
		e.Reason = "本人发言超过低参与阈值"
	case e.Self > 0 && e.LastSelf <= 0:
		e.Reason = "本人发言时间缺失"
	case e.LastSelf > 0 && last-e.LastSelf < 7*86400000:
		e.Reason = "最近 7 天内本人有发言"
	case e.Notices*10 >= e.Sample:
		e.Reason = "公告或安全提醒较多，保留显示"
	case e.Promo < 60 || e.Promo*100 < 45*e.Sample || e.PromoDays < 4:
		e.Reason = "持续促销证据不足"
	case e.Repeats < 20 || e.Repeats*10 < 3*e.Promo:
		e.Reason = "重复促销模板不足"
	default:
		e.Reason = "少有本人发言，多日促销密集且模板重复"
		return true
	}
	return false
}

func inspectGroup(tx *sql.Tx, key sessionKey, uid string) (GroupEvidence, bool, error) {
	var e GroupEvidence
	var unknown int
	args := []any{key.source, key.account, key.sessionID}
	const scope = ` from msg m where m.source=? and m.account=? and m.session_id=? and ` + conversationMessages
	err := tx.QueryRow(`select count(*),count(case when is_self=1 then 1 end),
 coalesce(max(case when is_self=1 then sent_at end),0),
 count(case when trim(coalesce(sender_id,''))='' or (sender_id=?)<>is_self then 1 end)`+scope, append([]any{uid}, args...)...).Scan(&e.Real, &e.Self, &e.LastSelf, &unknown)
	if err != nil {
		return e, false, err
	}
	e.Reliable = uid != "" && unknown == 0
	rows, err := tx.Query(`select sent_at,kind,is_self,substr(coalesce(text,''),1,512)`+scope+` and sent_at>0 order by sent_at desc,seq desc,id desc limit 2000`, args...)
	if err != nil {
		return e, false, err
	}
	defer rows.Close()
	days, promoDays := map[string]bool{}, map[string]bool{}
	seen := map[string]bool{}
	var last int64
	for rows.Next() {
		var at int64
		var kind, txt string
		var self bool
		if err = rows.Scan(&at, &kind, &self, &txt); err != nil {
			return e, false, err
		}
		if last == 0 {
			last = at
		}
		day := time.UnixMilli(at).Format(time.DateOnly)
		days[day] = true
		e.Sample++
		if self || kind != "text" {
			continue
		}
		if notice.MatchString(txt) {
			e.Notices++
			continue
		}
		if tmpl := adTemplate(txt); tmpl != "" {
			e.Promo++
			promoDays[day] = true
			if seen[tmpl] {
				e.Repeats++
			}
			seen[tmpl] = true
		}
	}
	if err = rows.Err(); err != nil {
		return e, false, err
	}
	e.Days, e.PromoDays = len(days), len(promoDays)
	matched := e.classify(last)
	return e, matched, nil
}

const refreshHidden = `update group_signal as g set hidden=coalesce(
 (select choice='hide' from group_choice c where c.source=g.source and c.account=g.account and c.session_id=g.session_id),
 matched and (select automatic from group_config where id=1))`

func scanVersion(m archive.Manifest) string { return "2|" + fingerprint(m) + "|" + m.SelfUID }

// 已有索引只在初次升级或规则版本变化时补算。导入发生变化时与账号索引同事务刷新。
func (x *Index) ensureGroupScan(m archive.Manifest) error {
	var version string
	err := x.db.QueryRow("select version from group_scan where source=? and account=?", m.Source, m.Account).Scan(&version)
	if err == nil && version == scanVersion(m) {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	tx, err := x.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = refreshGroupScan(tx, m); err != nil {
		return err
	}
	return tx.Commit()
}

func refreshGroupScan(tx *sql.Tx, m archive.Manifest) error {
	if _, err := tx.Exec("delete from group_signal where source=? and account=?", m.Source, m.Account); err != nil {
		return err
	}
	rows, err := tx.Query("select session_id from session where source=? and account=? and type='group' and messages>0", m.Source, m.Account)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	uid := strings.TrimSpace(m.SelfUID)
	// 老归档不凭群名或“没人发言”推断本人，要求账号内存在唯一明确的本人发送方。
	if uid == "" && len(ids) > 0 {
		if err = tx.QueryRow(`select case when min(sender_id)=max(sender_id) then min(sender_id) else '' end
 from msg where source=? and account=? and is_self=1 and sender_id<>''`, m.Source, m.Account).Scan(&uid); err != nil {
			return err
		}
	}
	for _, id := range ids {
		e, matched, err := inspectGroup(tx, sessionKey{m.Source, m.Account, id}, uid)
		if err != nil {
			return err
		}
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("insert into group_signal(source,account,session_id,matched,evidence) values(?,?,?,?,?)", m.Source, m.Account, id, matched, string(b)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(refreshHidden+" where g.source=? and g.account=?", m.Source, m.Account); err != nil {
		return err
	}
	_, err = tx.Exec("insert or replace into group_scan values(?,?,?)", m.Source, m.Account, scanVersion(m))
	return err
}

func visibleGroupSQL(alias string) string {
	return fmt.Sprintf(`not exists(select 1 from group_signal g where g.hidden=1 and g.source=%[1]s.source and g.account=%[1]s.account and g.session_id=%[1]s.session_id)`, alias)
}

func analysisSQL(alias string) string {
	return "((select include_hidden from group_config where id=1) or not exists(select 1 from group_signal where hidden=1) or " + visibleGroupSQL(alias) + ")"
}

type GroupChoice struct {
	Action  string `json:"action"`
	Enabled *bool  `json:"enabled"`
	Source  string `json:"source"`
	Account string `json:"account"`
	ID      string `json:"id"`
}

var ErrGroupChoice = errors.New("无效的群聊设置或群聊已不存在")

func (x *Index) SetGroupChoice(ctx context.Context, c GroupChoice) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch c.Action {
	case "automatic", "include":
		if c.Enabled == nil {
			return ErrGroupChoice
		}
		field := "automatic"
		if c.Action == "include" {
			field = "include_hidden"
		}
		_, err = tx.Exec("update group_config set "+field+"=? where id=1", *c.Enabled)
	case "keep", "hide", "auto":
		if c.Source == "" || c.Source == "mix" || c.Account == "" || c.ID == "" {
			return ErrGroupChoice
		}
		keys := []any{c.Source, c.Account, c.ID}
		var one int
		err = tx.QueryRow("select 1 from session where type='group' and source=? and account=? and session_id=?", keys...).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrGroupChoice
		}
		if err != nil {
			return err
		}
		if c.Action == "auto" {
			_, err = tx.Exec("delete from group_choice where source=? and account=? and session_id=?", keys...)
		} else {
			_, err = tx.Exec("insert or replace into group_choice values(?,?,?,?)", append(keys, c.Action)...)
		}
	default:
		return ErrGroupChoice
	}
	if err != nil {
		return err
	}
	if c.Action != "include" {
		if _, err = tx.Exec(refreshHidden); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type GroupItem struct {
	Session  model.Session `json:"session"`
	Choice   string        `json:"choice"`
	Hidden   bool          `json:"hidden"`
	Matched  bool          `json:"matched"`
	Evidence GroupEvidence `json:"evidence"`
}
type GroupReport struct {
	Automatic      bool        `json:"automatic"`
	Include        bool        `json:"include"`
	Total          int         `json:"total"`
	Hidden         int         `json:"hidden"`
	Messages       int         `json:"messages"`
	HiddenMessages int         `json:"hiddenMessages"`
	Groups         []GroupItem `json:"groups,omitempty"`
}

func (x *Index) GroupReport(ctx context.Context, f Filter, details bool) (GroupReport, error) {
	var out GroupReport
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = tx.QueryRow("select automatic,include_hidden from group_config where id=1").Scan(&out.Automatic, &out.Include); err != nil {
		return out, err
	}
	where, args := f.where("s")
	from := ` from session s join group_signal g using(source,account,session_id) left join group_choice c using(source,account,session_id)` + where
	err = tx.QueryRow(`select count(*),coalesce(sum(g.hidden),0),coalesce(sum(s.messages),0),coalesce(sum(g.hidden*s.messages),0)`+from, args...).Scan(&out.Total, &out.Hidden, &out.Messages, &out.HiddenMessages)
	if err != nil || !details {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `select s.source,s.account,s.session_id,coalesce(s.name,''),coalesce(s.remark,''),s.last_at,s.messages,g.hidden,g.matched,coalesce(c.choice,'auto'),g.evidence`+from+` order by g.hidden desc,g.matched desc,s.last_at desc`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item GroupItem
		var at int64
		var raw string
		s := &item.Session
		if err = rows.Scan(&s.Source, &s.Account, &s.ID, &s.Name, &s.Remark, &at, &s.Messages, &item.Hidden, &item.Matched, &item.Choice, &raw); err != nil {
			return out, err
		}
		s.Type = model.SessionGroup
		s.LastAt = fromMillis(at)
		if err = json.Unmarshal([]byte(raw), &item.Evidence); err != nil {
			return out, err
		}
		out.Groups = append(out.Groups, item)
	}
	return out, rows.Err()
}

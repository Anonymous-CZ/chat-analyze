//go:build windows

package wechat

import (
	"testing"

	"github.com/chenz/chat-analyze/internal/model"
)

// 勾选顺序不应该决定落盘顺序：会话顺序沿用读库顺序，前端勾选只是过滤条件。
func TestFilterSessionsKeepsSourceOrder(t *testing.T) {
	sessions := []model.Session{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	got, err := filterSessions(sessions, []string{"c", "a"})
	if err != nil {
		t.Fatalf("filterSessions: %v", err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "c" {
		t.Fatalf("过滤结果 = %+v", got)
	}
}

// 一个都没匹配到必须报错：静默产出一份空归档比失败更难排查。
func TestFilterSessionsRejectsUnknownIDs(t *testing.T) {
	if _, err := filterSessions([]model.Session{{ID: "a"}}, []string{"gone"}); err == nil {
		t.Fatal("应返回错误")
	}
}

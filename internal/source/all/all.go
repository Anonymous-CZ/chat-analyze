// Package all 汇总注册全部来源适配器。
//
// 单独成包是为了避免循环依赖：
// 适配器包需要 source 包里的接口定义，因此 source 包不能反过来 import 适配器。
// 由 main / app 层 import 本包，凭空白导入完成注册。
//
// 新增一个聊天软件时，唯一需要改动的地方就是这里加一行 Register。
package all

import (
	// SQLite 驱动：必须带 sqlite_fts5 构建标签，否则检索会报「未启用 FTS5」。
	_ "github.com/mattn/go-sqlite3"

	"github.com/chenz/chat-analyze/internal/source"
	"github.com/chenz/chat-analyze/internal/source/dingtalk"
	"github.com/chenz/chat-analyze/internal/source/wechat"
)

func init() {
	source.Register(&wechat.Source{})
	source.Register(&dingtalk.Source{})
}

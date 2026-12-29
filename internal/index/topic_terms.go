package index

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chenz/chat-analyze/internal/model"
)

// 项目内手写的常用词与词性提示，不使用外部词库。只给实际命中的词打标签，
// 不做上下文消歧。未知汉字串保留可解释的相邻二字片段，绝不跨标点拼接。
type termRule struct {
	POS  string `json:"pos"`
	Stop bool   `json:"stop"`
}

var topicLexicon, longestTerm = func() (map[string]termRule, int) {
	rules := make(map[string]termRule)
	maxLen := 0
	add := func(pos string, stop bool, words string) {
		for _, word := range strings.Fields(words) {
			rules[word] = termRule{pos, stop}
			maxLen = max(maxLen, utf8.RuneCountInString(word))
		}
	}
	add("名词", false, `项目 方案 计划 需求 代码 版本 测试用例 用例 排期 进度 功能 数据 数据库 索引 体积 文件 文档 目录 结构 说明 表格 消息 记录 聊天记录 问题 细节 内容 结果 链接 账号 截图 图片 视频 语音 会议 会议室 时间 地点 地址 公司 同事 客户 朋友 老师 同学 学校 作业 考试 工作 电脑 手机 网络 系统 页面 界面 产品 订单 快递 礼物 生日 节日 天气 电影 音乐 游戏 咖啡 奶茶 火锅 早餐 午餐 晚餐 午饭 晚饭 地铁 公交 高铁 机票 酒店 旅行 旅游 北京 上海 广州 深圳 杭州 成都 重庆 人工智能 机器学习 中文 分词 关键词 词频 词云 话题 微信 钉钉`)
	add("时间词", false, "今天 明天 昨天 后天 前天 今晚 明晚 上午 中午 下午 晚上 早上 凌晨 周末 周一 周二 周三 周四 周五 周六 周日 下周 上周 今年 明年 去年 最近 现在 刚才")
	add("动词", false, `讨论 开会 确认 处理 修改 发布 上线 导出 导入 发送 搜索 分析 统计 安装 下载 打包 更新 同步 提交 分享 测试 检查 修复 设计 开发 解决 完成 安排 准备 参加 需要 知道 觉得 希望 喜欢 想念 看见 看完 收到 回复 联系 出发 回家 吃饭 睡觉 休息 运动 跑步 加班 上班 下班 学习 见面 聊天 出去 出差 出来 回来 等待 帮忙 推荐 担心 分开 调整`)
	add("形容词", false, "开心 快乐 高兴 难过 漂亮 可爱 好看 好吃 重要 清楚 方便 简单 复杂 正确 完整 合适 正常 顺利 安全 有趣 认真")
	add("代词", true, "我 你 他 她 它 我们 你们 他们 她们 这个 那个 这些 那些 自己 大家 什么 怎么 为什么 哪个 这里 那里 这边 那边 这 那 谁")
	add("助词", true, "的 了 吗 呢 吧 啊 呀 哦 嘛 得 地 过 着 啦 哈哈 嗯 好的 嗯嗯")
	add("未标注", true, "是 在 也 有 就 都 不 要 去 和 与 或 很 还 再 一下 可以 不是 没有 已经 因为 所以 但是 然后 还是 就是 如果 比较 一起 一个 还有 这样 对 不用 真的 谢谢 好")
	return rules, maxLen
}()

func topicTokens(body string, emit func(string)) {
	body = strings.TrimSpace(body)
	if body == "" {
		return
	}
	if strings.HasPrefix(body, "[") && strings.HasSuffix(body, "]") {
		for _, s := range model.AllKinds() {
			if s.Placeholder == body {
				return
			}
		}
	}
	runes := []rune(body)
	for i := 0; i < len(runes); {
		r := runes[i]
		if unicode.Is(unicode.Han, r) {
			j := i + 1
			for j < len(runes) && unicode.Is(unicode.Han, runes[j]) {
				j++
			}
			emitHan(runes[i:j], emit)
			i = j
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			j := i + 1
			for j < len(runes) && !unicode.Is(unicode.Han, runes[j]) && (unicode.IsLetter(runes[j]) || unicode.IsDigit(runes[j]) || runes[j] == '_') {
				j++
			}
			// 忽略过长标识符及纯数字，避免把流水号当成词项。
			word := string(runes[i:j])
			if j-i <= 40 && strings.IndexFunc(word, unicode.IsLetter) >= 0 {
				emit(strings.ToLower(word))
			}
			i = j
		} else {
			i++
		}
	}
}

func emitHan(s []rune, emit func(string)) {
	flush := func(part []rune) {
		if len(part) == 1 {
			emit(string(part))
		}
		for i := 1; i < len(part); i++ {
			emit(string(part[i-1 : i+1]))
		}
	}
	start := 0
	for i := 0; i < len(s); {
		n := min(longestTerm, len(s)-i)
		for ; n > 0; n-- {
			if _, ok := topicLexicon[string(s[i:i+n])]; ok {
				break
			}
		}
		if n == 0 {
			i++
			continue
		}
		flush(s[start:i])
		emit(string(s[i : i+n]))
		i += n
		start = i
	}
	flush(s[start:])
}

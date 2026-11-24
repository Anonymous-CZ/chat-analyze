package source

import (
	"fmt"
	"sort"
	"sync"
)

var (
	regMu   sync.RWMutex
	regList []Source
	regByID = map[string]Source{}
)

// Register 注册一个适配器。只应在 init 阶段由 builtin() 调用。
func Register(s Source) {
	if s == nil || s.ID() == "" {
		panic("source: 注册了空的适配器")
	}
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := regByID[s.ID()]; dup {
		panic("source: 重复注册 " + s.ID())
	}
	regByID[s.ID()] = s
	regList = append(regList, s)
}

// Get 按 ID 取适配器。
func Get(id string) (Source, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	s, ok := regByID[id]
	return s, ok
}

// All 返回已注册适配器，按 ID 排序保证输出稳定。
func All() []Source {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Source, len(regList))
	copy(out, regList)
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// MustGet 在启动装配时使用，缺失即视为编译配置错误。
func MustGet(id string) (Source, error) {
	s, ok := Get(id)
	if !ok {
		return nil, fmt.Errorf("未找到来源适配器 %q，已注册: %v", id, IDs())
	}
	return s, nil
}

// IDs 返回全部已注册的 ID，用于错误信息与诊断。
func IDs() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(regList))
	for _, s := range regList {
		out = append(out, s.ID())
	}
	sort.Strings(out)
	return out
}

package sticker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/chenz/chat-analyze/internal/ai"
)

func TestClassifyOneSavesLabel(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.Save("k1", ".png", []byte("fake-png"), "wechat", ""); err != nil {
		t.Fatal(err)
	}
	item, ok := st.Get("k1")
	if !ok {
		t.Fatal("表情未写入")
	}

	vision := func(_ context.Context, prompt string, images []ai.ImagePart) (string, error) {
		if len(images) != 1 {
			t.Errorf("单张打标应只送 1 张图，实际 %d", len(images))
		}
		return `[{"i":1,"label":"点赞","tags":["情绪-认可","用途-回复"],"confidence":0.9}]`, nil
	}
	got, err := st.ClassifyOne(context.Background(), item, vision, "test-model", "")
	if err != nil {
		t.Fatalf("ClassifyOne: %v", err)
	}
	if got.AILabel != "点赞" {
		t.Fatalf("aiLabel = %q，期望 点赞", got.AILabel)
	}
	if got.Status != "ai" {
		t.Fatalf("status = %q，期望 ai", got.Status)
	}
	if got.AIModel != "test-model" {
		t.Fatalf("aiModel = %q", got.AIModel)
	}
}

// 联合上下文：每张图的聊天记录要按顺序拼进提示词。
func TestClassifyIncludesChatContext(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Save("k1", ".png", []byte("fake-png"), "wechat", ""); err != nil {
		t.Fatal(err)
	}
	item, _ := st.Get("k1")

	var seen string
	vision := func(_ context.Context, prompt string, _ []ai.ImagePart) (string, error) {
		seen = prompt
		return `[{"i":1,"label":"谢谢","tags":["用途-感谢"],"confidence":0.8}]`, nil
	}
	if _, err := st.Classify(context.Background(), []Item{item}, vision, "m", 1,
		func(Item) string { return "妈：谢谢老板" }, nil, nil); err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if !strings.Contains(seen, "图 1") || !strings.Contains(seen, "谢谢老板") {
		t.Fatalf("提示词里没有带上上下文:\n%s", seen)
	}
}

// 每处理完一张都要回调一次 key，前端才能逐张撤 loading。
func TestClassifyReportsEachItem(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, k := range []string{"k1", "k2"} {
		if err := st.Save(k, ".png", []byte("img-"+k), "wechat", ""); err != nil {
			t.Fatal(err)
		}
	}
	items := make([]Item, 0, 2)
	for _, k := range []string{"k1", "k2"} {
		it, ok := st.Get(k)
		if !ok {
			t.Fatalf("表情 %s 未写入", k)
		}
		items = append(items, it)
	}

	vision := func(_ context.Context, _ string, _ []ai.ImagePart) (string, error) {
		return `[{"i":1,"label":"甲","tags":[],"confidence":0.7},{"i":2,"label":"乙","tags":[],"confidence":0.7}]`, nil
	}
	var done []string
	if _, err := st.Classify(context.Background(), items, vision, "m", 2, nil,
		func(key string) { done = append(done, key) }, nil); err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if len(done) != 2 {
		t.Fatalf("应有 2 次逐张回调，实际 %v", done)
	}
}

// 供应商偶发 502 时跳过这一批继续，而不是让整批作废。
func TestClassifySkipsFailedChunk(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var items []Item
	for _, k := range []string{"k1", "k2"} {
		if err := st.Save(k, ".png", []byte("img-"+k), "wechat", ""); err != nil {
			t.Fatal(err)
		}
		it, _ := st.Get(k)
		items = append(items, it)
	}

	calls := 0
	vision := func(_ context.Context, _ string, _ []ai.ImagePart) (string, error) {
		calls++
		if calls == 1 {
			return "", errors.New(`模型服务返回 502: {"message":"engine is not available temporarily"}`)
		}
		return `[{"i":1,"label":"甲","tags":[],"confidence":0.7}]`, nil
	}
	var released []string
	ok, err := st.Classify(context.Background(), items, vision, "m", 1, nil,
		func(key string) { released = append(released, key) }, nil)
	if err != nil {
		t.Fatalf("单批失败不应中断整批: %v", err)
	}
	if ok != 1 {
		t.Fatalf("成功数 = %d，期望 1", ok)
	}
	if len(released) != 2 {
		t.Fatalf("两张都应放行（失败那张也不能一直 loading），实际 %v", released)
	}
}

func TestClassifyOnePropagatesVisionError(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Save("k1", ".png", []byte("fake-png"), "wechat", ""); err != nil {
		t.Fatal(err)
	}
	item, _ := st.Get("k1")

	want := errors.New("lookup token.sensenova.cn: no such host")
	_, err = st.ClassifyOne(context.Background(), item, func(context.Context, string, []ai.ImagePart) (string, error) {
		return "", want
	}, "m", "")
	if !errors.Is(err, want) {
		t.Fatalf("应原样返回模型错误，得到 %v", err)
	}
}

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
		func(Item) string { return "妈：谢谢老板" }, nil); err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if !strings.Contains(seen, "图 1") || !strings.Contains(seen, "谢谢老板") {
		t.Fatalf("提示词里没有带上上下文:\n%s", seen)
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

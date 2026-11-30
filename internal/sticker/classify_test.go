package sticker

import (
	"context"
	"errors"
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
	got, err := st.ClassifyOne(context.Background(), item, vision, "test-model")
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
	}, "m")
	if !errors.Is(err, want) {
		t.Fatalf("应原样返回模型错误，得到 %v", err)
	}
}

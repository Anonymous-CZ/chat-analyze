package sticker

import "testing"

// 来源筛选：列表与「待打标」都要按微信 / 钉钉收窄。
func TestListFiltersBySource(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Save("w1", ".png", []byte("wechat-img"), "wechat", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.Save("d1", ".png", []byte("ding-img"), "dingtalk", ""); err != nil {
		t.Fatal(err)
	}

	items, _, err := st.List("all", 0, 0, "wechat", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Key != "w1" {
		t.Fatalf("微信筛选结果错误: %+v", items)
	}

	pending, err := st.PendingForAI("all", 0, 0, "dingtalk", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Key != "d1" {
		t.Fatalf("钉钉待打标结果错误: %+v", pending)
	}
}

func TestListAndPendingFilterByHits(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// key-a 被引用 3 次，key-b 只有 1 次（模拟混进来的照片）。
	for i := 0; i < 3; i++ {
		if err := st.Save("key-a", ".png", []byte{byte(i)}, "dingtalk", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Save("key-b", ".png", []byte("photo"), "dingtalk", ""); err != nil {
		t.Fatal(err)
	}

	all, stats, err := st.List("all", 0, 0, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || stats.Total != 2 {
		t.Fatalf("全量列表错误: %d 条 / %+v", len(all), stats)
	}

	filtered, _, err := st.List("all", 2, 0, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].Key != "key-a" || filtered[0].Hits != 3 {
		t.Fatalf("引用次数筛选错误: %+v", filtered)
	}

	// 「仅 1 次」用来找混进来的照片。
	once, _, err := st.List("all", 0, 1, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(once) != 1 || once[0].Key != "key-b" {
		t.Fatalf("仅 1 次筛选错误: %+v", once)
	}

	// AI 打标必须跟随同一套筛选。
	pending, err := st.PendingForAI("all", 2, 0, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Key != "key-a" {
		t.Fatalf("AI 待标注未应用引用次数筛选: %+v", pending)
	}

	pending, err = st.PendingForAI("all", 0, 0, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("不限引用次数时应有两张: %+v", pending)
	}

	if _, err := st.Bulk([]string{"key-a"}, "ignore"); err != nil {
		t.Fatal(err)
	}
	pending, err = st.PendingForAI("all", 0, 0, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Key != "key-b" {
		t.Fatalf("已忽略的条目不应再次打标: %+v", pending)
	}

	pending, err = st.PendingForAI("ignored", 0, 0, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("已忽略筛选下不应有可打标条目: %+v", pending)
	}

	pending, err = st.PendingForAI("new", 5, 0, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("引用次数 ≥ 5 应该为空: %+v", pending)
	}
}

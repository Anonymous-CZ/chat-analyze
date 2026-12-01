package sticker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenz/chat-analyze/internal/ai"
)

// VisionFunc 一次带图请求：prompt + 若干图 → 模型原始输出。
type VisionFunc func(ctx context.Context, prompt string, images []ai.ImagePart) (string, error)

// SystemPrompt 归类请求的 system 提示词。
const SystemPrompt = `你在为聊天软件里的表情包做标注。输出必须是严格合法的 JSON，不要任何解释或 Markdown 围栏。`

func classifyPrompt(n int) string {
	return fmt.Sprintf(`下面会依次给出 %d 张聊天表情/贴图。

请为每一张输出一条标注，组成 JSON 数组，顺序必须与图片顺序一致：
[{"i":1,"label":"无语","tags":["情绪-无语","用途-嘲讽"],"confidence":0.9}]

规则：
1. label：不超过 10 个汉字，说明这张图表达的情绪、态度或梗（如“点赞”“狗头保命”“谢谢老板”）。看不清或没有明确含义时写“无法识别”。
2. tags：2~4 个，格式固定为“类别-词”，类别只能是：情绪 / 动作 / 用途 / 对象。
3. confidence：0~1，表示你对 label 的把握；模糊的梗图不要给高分。
4. 只输出 JSON 数组。`, n)
}

type aiResult struct {
	Index      int      `json:"i"`
	Label      string   `json:"label"`
	Tags       []string `json:"tags"`
	Confidence float64  `json:"confidence"`
}

// Classify 对给定表情批量打标，返回成功写入的数量。
//
// 分批送图（默认 4 张/次）：一次一张最准但请求数多，一次太多模型容易串号。
// onItem 每处理完一张就回调一次（成功或失败都算），前端据此逐张撤掉 loading。
func (s *Store) Classify(
	ctx context.Context,
	items []Item,
	vision VisionFunc,
	modelName string,
	batch int,
	contextFor func(Item) string,
	onItem func(key string),
	progress func(done, total, ok int, msg string),
) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	if vision == nil {
		return 0, fmt.Errorf("没有可用的视觉模型")
	}
	if batch <= 0 || batch > 8 {
		batch = 4
	}

	total := len(items)
	done, okCount := 0, 0
	// 连续失败计数：偶发失败跳过继续，连续 3 批失败说明服务真的挂了。
	consecutiveFail := 0

	for start := 0; start < total; start += batch {
		if ctx.Err() != nil {
			return okCount, ctx.Err()
		}
		end := minInt(start+batch, total)
		chunk := items[start:end]

		images := make([]ai.ImagePart, 0, len(chunk))
		valid := make([]Item, 0, len(chunk))
		for _, it := range chunk {
			data, mime, err := s.imageForAI(it)
			if err != nil {
				done++
				if onItem != nil {
					onItem(it.Key)
				}
				if progress != nil {
					progress(done, total, okCount, fmt.Sprintf("读取失败：%v", err))
				}
				continue
			}
			images = append(images, ai.ImagePart{Data: data, Mime: mime})
			valid = append(valid, it)
		}
		if len(images) == 0 {
			continue
		}

		prompt := classifyPrompt(len(images))
		if contextFor != nil {
			prompt += contextBlock(valid, contextFor)
		}
		raw, err := vision(ctx, prompt, images)
		if err != nil {
			if ctx.Err() != nil {
				return okCount, ctx.Err()
			}
			// 供应商偶发 502（engine is not available）不该让整批作废：
			// 跳过这一批、把这些 key 放行，继续标后面的；连续失败 3 批才整体报错。
			consecutiveFail++
			done += len(valid)
			if onItem != nil {
				for _, it := range valid {
					onItem(it.Key)
				}
			}
			if progress != nil {
				progress(done, total, okCount,
					fmt.Sprintf("模型服务异常，已跳过 %d 张：%v", len(valid), err))
			}
			if consecutiveFail >= 3 {
				return okCount, err
			}
			continue
		}
		consecutiveFail = 0

		results, perr := parseResults(raw, len(images))
		if perr != nil {
			done += len(images)
			// 整批解析失败也算处理过，否则前端这几张会一直转圈。
			if onItem != nil {
				for _, it := range chunk {
					onItem(it.Key)
				}
			}
			if progress != nil {
				progress(done, total, okCount, "模型返回无法解析："+perr.Error())
			}
			continue
		}

		for i, r := range results {
			if i >= len(valid) {
				break
			}
			key := valid[i].Key
			if strings.TrimSpace(r.Label) != "" {
				if err := s.SaveAI(key, r.Label, r.Tags, r.Confidence, modelName); err == nil {
					okCount++
				}
			}
			if onItem != nil {
				onItem(key)
			}
		}
		// 模型少给了几条结果时，剩下的也要放行，避免永久 loading。
		for i := len(results); i < len(valid); i++ {
			if onItem != nil {
				onItem(valid[i].Key)
			}
		}
		done += len(chunk)
		if progress != nil {
			progress(done, total, okCount, fmt.Sprintf("已标注 %d 张", okCount))
		}
	}
	return okCount, nil
}

// ClassifyOne 给单张表情打标（页面悬浮按钮用），同步返回写入后的条目。
//
// 走和批量一样的提示词与解析逻辑：一次只送一张图，避免模型串号。
// chatContext 非空时一并送给模型，帮助它理解这张表情当时的语气。
func (s *Store) ClassifyOne(ctx context.Context, it Item, vision VisionFunc, modelName, chatContext string) (Item, error) {
	if vision == nil {
		return Item{}, fmt.Errorf("没有可用的视觉模型")
	}
	data, mime, err := s.imageForAI(it)
	if err != nil {
		return Item{}, fmt.Errorf("读取表情文件失败: %w", err)
	}
	prompt := classifyPrompt(1)
	if strings.TrimSpace(chatContext) != "" {
		prompt += contextBlock([]Item{it}, func(Item) string { return chatContext })
	}
	raw, err := vision(ctx, prompt, []ai.ImagePart{{Data: data, Mime: mime}})
	if err != nil {
		return Item{}, err
	}
	results, err := parseResults(raw, 1)
	if err != nil {
		return Item{}, err
	}
	r := results[0]
	if strings.TrimSpace(r.Label) == "" {
		return Item{}, fmt.Errorf("模型没有给出标签")
	}
	if err := s.SaveAI(it.Key, r.Label, r.Tags, r.Confidence, modelName); err != nil {
		return Item{}, err
	}
	updated, ok := s.Get(it.Key)
	if !ok {
		return Item{}, fmt.Errorf("表情不存在")
	}
	return updated, nil
}

// contextBlock 把每张表情所在聊天的上下文拼进提示词。
func contextBlock(items []Item, contextFor func(Item) string) string {
	var sb strings.Builder
	sb.WriteString("\n\n下面按顺序给出每张图所在聊天的上下文，用来判断这张表情当时的语气与场景：\n")
	for i, it := range items {
		ctx := strings.TrimSpace(contextFor(it))
		fmt.Fprintf(&sb, "图 %d：", i+1)
		if ctx == "" {
			sb.WriteString("（无可用上下文）")
		} else {
			sb.WriteString("\n")
			sb.WriteString(ctx)
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func (s *Store) imageForAI(it Item) ([]byte, string, error) {
	path := filepath.Join(s.imgDir, it.Key+it.Ext)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	// 单张超过 4MB 的多半是表情包长图，直接送会挤爆上下文，跳过更稳。
	if len(data) > 4<<20 {
		return nil, "", fmt.Errorf("图片过大")
	}
	return data, mimeOf(it.Ext), nil
}

func mimeOf(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	default:
		return "image/png"
	}
}

// parseResults 从模型输出里抠出 JSON 数组。
// 模型经常裹 ```json 围栏或在数组前后加解释，所以要容错。
func parseResults(raw string, want int) ([]aiResult, error) {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "["); i >= 0 {
		if j := strings.LastIndex(s, "]"); j > i {
			s = s[i : j+1]
		}
	}

	var arr []aiResult
	if err := json.Unmarshal([]byte(s), &arr); err == nil && len(arr) > 0 {
		return arr, nil
	}

	// 有些模型会输出 {"items":[...]} 这种包了一层的结构。
	var wrapped struct {
		Items []aiResult `json:"items"`
		Data  []aiResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(s), &wrapped); err == nil {
		if len(wrapped.Items) > 0 {
			return wrapped.Items, nil
		}
		if len(wrapped.Data) > 0 {
			return wrapped.Data, nil
		}
	}
	return nil, fmt.Errorf("期望 %d 条标注，输出不是合法 JSON 数组", want)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

package sticker

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// 预设风格卡注册表（docs/10 v2 §4）：读模板注册器同目录的 style_cards.json
// （约定 example/assets/templates/style_cards.json，随模板目录走，由
// STICKER_TEMPLATES_DIR 覆盖同步生效）。首版常量文件表；后台化后换迁移种子，
// 本类型只换实现不改调用面。文件缺失/坏 JSON = 空卡集（预设风格全拒 400，
// 不 panic——运行期目录缺失是合法状态，与 TemplateRegistry 同口径）。

// StyleCard 是一张预设风格卡。
type StyleCard struct {
	ID       string `json:"id"`       // 如 ocean（POST styleId 用）
	Label    string `json:"label"`    // 中文展示名，如 "海洋"
	PromptEn string `json:"promptEn"` // S0 i2i 的风格描述词（整段 prompt）
}

// StyleCardSet 是风格卡的文件注册器：懒加载 + 内存缓存，并发安全。
type StyleCardSet struct {
	dir string
	log *slog.Logger

	mu     sync.RWMutex
	cards  []StyleCard
	byID   map[string]StyleCard
	loaded bool
}

// NewStyleCards 建风格卡注册表。dir 为模板根目录（与 NewTemplateRegistry 同一
// 目录约定，style_cards.json 直接放该目录下）。
func NewStyleCards(dir string, log *slog.Logger) *StyleCardSet {
	if log == nil {
		log = slog.Default()
	}
	return &StyleCardSet{dir: dir, log: log}
}

// Get 按 id 取卡；第二个返回值指出是否存在。
func (s *StyleCardSet) Get(id string) (StyleCard, bool) {
	s.ensure()
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.byID[id]
	return c, ok
}

// List 返回全部卡（文件序）。
func (s *StyleCardSet) List() []StyleCard {
	s.ensure()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]StyleCard{}, s.cards...)
}

// Reload 重新读盘（卡上架/热更后调用；测试用它注入 fixture）。
func (s *StyleCardSet) Reload() {
	s.mu.Lock()
	s.loaded = false
	s.mu.Unlock()
	s.ensure()
}

func (s *StyleCardSet) ensure() {
	s.mu.RLock()
	if s.loaded {
		s.mu.RUnlock()
		return
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded { // 双检：并发首调只读一次
		return
	}
	s.cards, s.byID = s.scan()
	s.loaded = true
}

func (s *StyleCardSet) scan() ([]StyleCard, map[string]StyleCard) {
	out := []StyleCard{}
	byID := map[string]StyleCard{}
	path := filepath.Join(s.dir, "style_cards.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			s.log.Warn("sticker style cards unreadable; preset styles disabled", "path", path, "err", err)
		}
		return out, byID
	}
	var parsed struct {
		Cards []StyleCard `json:"cards"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		s.log.Warn("sticker style cards invalid JSON; preset styles disabled", "path", path, "err", err)
		return out, byID
	}
	for _, c := range parsed.Cards {
		if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.PromptEn) == "" {
			s.log.Warn("sticker style card skipped: id/promptEn required", "id", c.ID)
			continue
		}
		if _, dup := byID[c.ID]; dup {
			s.log.Warn("sticker style card skipped: duplicate id", "id", c.ID)
			continue
		}
		out = append(out, c)
		byID[c.ID] = c
	}
	return out, byID
}

// styleSource 词表（generations.style_source，迁移 1013）。
const (
	StyleSourceTemplate = "template"
	StyleSourceCustom   = "custom"
)

// presetStyleSource 返回预设卡来源值 "preset:<cardId>"。
func presetStyleSource(cardID string) string { return "preset:" + cardID }

// styleInputs 是 generations.style_brief 列的落库形状。1013 的列注释是
// 「自定义风格原文」，但 S1 规划还需要内容主题 brief——两个自由文本一列装下
// 只能结构化：本任务显式传了 style 或 brief 时写 JSON 对象（worker 侧
// parseStyleInputs 解析）；纯文本形状（历史/手工行）按整串 = 自定义风格原文
// 兼容读取。缺列语义（两文本全空）仍写 NULL。
type styleInputs struct {
	Style string `json:"style,omitempty"` // 自定义风格原文（styleId=custom 时）
	Brief string `json:"brief,omitempty"` // 内容主题（S1 规划输入）
}

// encodeStyleInputs 序列化 style_brief 落库值；两者全空返回 ""（写 NULL）。
func encodeStyleInputs(style, brief string) string {
	if style == "" && brief == "" {
		return ""
	}
	b, err := json.Marshal(styleInputs{Style: style, Brief: brief})
	if err != nil { // 两个 string 字段，序列化不会失败；防御性兜底
		return ""
	}
	return string(b)
}

// parseStyleInputs 解析 style_brief 列值 → (自定义风格原文, 内容主题)。
// JSON 对象形状按字段拆；其余非空文本按整串 = 自定义风格原文兼容。
func parseStyleInputs(raw string) (style, brief string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	var si styleInputs
	if err := json.Unmarshal([]byte(raw), &si); err == nil && (si.Style != "" || si.Brief != "") {
		return si.Style, si.Brief
	}
	return raw, ""
}

// validateStyleInputs 校验 POST /generations 的风格输入（docs/10 v2 §4/§6）：
// 返回 (styleID 落库值, styleSource, 自定义风格原文, brief, 错误)。
//   - 都不传 → ("default", template, "", "")，默认路径零额外调用；
//   - styleId=custom → styleBrief 必填（≤200 字）；
//   - styleId=预设卡 id → 卡必须存在（卡集 nil = 全拒）；
//   - styleBrief 只在 custom 语义下合法；brief ≤200 字，与风格正交。
func validateStyleInputs(cards *StyleCardSet, styleID, styleBrief, brief string) (string, string, string, string, error) {
	styleID = strings.TrimSpace(styleID)
	styleBrief = strings.TrimSpace(styleBrief)
	brief = strings.TrimSpace(brief)
	if n := utf8Len(styleBrief); n > MaxStyleBriefLen {
		return "", "", "", "", fmt.Errorf("styleBrief 超长（%d/%d 字）", n, MaxStyleBriefLen)
	}
	if n := utf8Len(brief); n > MaxStyleBriefLen {
		return "", "", "", "", fmt.Errorf("brief 超长（%d/%d 字）", n, MaxStyleBriefLen)
	}
	switch {
	case styleID == "" && styleBrief == "":
		return "default", StyleSourceTemplate, "", brief, nil
	case styleID == StyleIDCustom:
		if styleBrief == "" {
			return "", "", "", "", fmt.Errorf("styleId=custom 时 styleBrief 必填")
		}
		return StyleIDCustom, StyleSourceCustom, styleBrief, brief, nil
	case styleID == "":
		// 只传了 brief：默认路径 + 内容规划（style 壳仍走模板）。
		return "default", StyleSourceTemplate, "", brief, nil
	default:
		if styleBrief != "" {
			return "", "", "", "", fmt.Errorf("styleBrief 仅在 styleId=custom 时合法")
		}
		if cards == nil {
			return "", "", "", "", fmt.Errorf("未知风格卡: %q", styleID)
		}
		if _, ok := cards.Get(styleID); !ok {
			return "", "", "", "", fmt.Errorf("未知风格卡: %q", styleID)
		}
		return styleID, presetStyleSource(styleID), "", brief, nil
	}
}

// 常量：styleId=custom 保留字与两段自由文本的字数上限（docs/10 v2 §4：≤200 字）。
const (
	StyleIDCustom    = "custom"
	MaxStyleBriefLen = 200
)

// utf8Len 按字符（rune）计数——「200 字」的中文口径。
func utf8Len(s string) int { return len([]rune(s)) }

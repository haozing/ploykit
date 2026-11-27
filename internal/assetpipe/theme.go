package assetpipe

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Theme 是一个主题的**定义**——A 步（A2/A3）的唯一输入。
//
// 只有「这是什么主题、什么风格」，**没有物品清单**：A3 满摆场景里摆哪些件由
// AI 自己决定，B0 再看图把件认出来。场景里有哪些件是 B0 的**产出**，不是
// 事先写好的输入——事先写清单等于替 B0 做了判断，还做在了图存在之前。
type Theme struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	// Subject 是主题内容描述：这是个什么地方、卖什么/有什么氛围。A3 靠它决定
	// 摆什么。只描述场所与氛围，**不逐件列举物品**（列举就回到了「照单填格」）。
	Subject string `json:"subject"`
	// Style 是全主题统一的画风描述（A2/A3/F1 共用，保证风格一致）。
	Style string `json:"style"`
	// ShellStyle 是 A2 房间壳的风格描述（墙面/地面/踢脚线）。
	ShellStyle string `json:"shell_style"`
	// TargetCount 是期望的物品数量：给 A3 一个「摆多少」的量级指引，B0 盘点后
	// 也据此判断场景太满还是太空。零值 = DefaultTargetCount。
	TargetCount int `json:"target_count,omitempty"`
}

// DefaultTargetCount 是缺省期望件数：现有模板结构是 5 张 × 6 件 = 30。
const DefaultTargetCount = 30

// LoadTheme 读主题定义并校验。
func LoadTheme(path string) (*Theme, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("assetpipe: 读主题定义失败: %w", err)
	}
	var t Theme
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("assetpipe: 主题定义 JSON 无效 %s: %w", path, err)
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if t.TargetCount <= 0 {
		t.TargetCount = DefaultTargetCount
	}
	return &t, nil
}

// Validate 检查主题定义：id、主题内容、风格、房间壳风格都要有。
func (t *Theme) Validate() error {
	if strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("assetpipe: 主题定义缺 id")
	}
	if strings.TrimSpace(t.Subject) == "" {
		return fmt.Errorf("assetpipe: 主题 %s 缺 subject（主题内容描述，A3 靠它决定摆什么）", t.ID)
	}
	if strings.TrimSpace(t.Style) == "" {
		return fmt.Errorf("assetpipe: 主题 %s 缺 style（画风描述）", t.ID)
	}
	if strings.TrimSpace(t.ShellStyle) == "" {
		return fmt.Errorf("assetpipe: 主题 %s 缺 shell_style（房间壳风格）", t.ID)
	}
	return nil
}

// Count 返回期望件数（已填缺省）。
func (t *Theme) Count() int { return t.TargetCount }

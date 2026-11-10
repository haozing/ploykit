package theme

import (
	"fmt"
	"strings"
)

// LLM 输出复检与钳制（滥用过滤第二层，纯函数零 LLM）。违例分两档：
//   - 结构不合法 / 禁词 / 去重违例 / rug 非平铺 → error（AnalyzeTheme 捕获后重试
//     ≤PlanRetries，仍败词表兜底）；
//   - 超长文本 / 超数列表 / characters_policy 非法 → 静默钳到上限（内容语义无损）。
//
// rug 硬校验：对齐 sticker/plan.go rugLike 词表纪律，这里从软升硬——ThemeSpec 的
// items 会被装配器直接消费成生成 prompt，非平铺件会毁掉 sheet5 的 flat_top 生成。
//
// clamp 先于禁词复检：禁词检查针对的是最终出场的文本（钳制截断可能恰好剪掉
// 违禁后缀——出场的干净才算干净）。

// rugRoots rug_floor 类平铺词词根（子串小写匹配；doormat 被 mat 覆盖，列出仅为
// 对齐 plan.go rugLike 词表可读性）。
var rugRoots = []string{"rug", "mat", "carpet", "blanket", "doormat", "pad"}

// rugRoot 报告 desc 是否含平铺词词根。
func rugRoot(desc string) bool {
	d := strings.ToLower(desc)
	for _, w := range rugRoots {
		if strings.Contains(d, w) {
			return true
		}
	}
	return false
}

// clampStrings 列表钳制：超数截断、逐条词边界钳长、丢空条。
func clampStrings(in []string, maxCount, maxLen int) []string {
	if len(in) > maxCount {
		in = in[:maxCount]
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = clampText(s, maxLen); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// clampValidate 复检并钳制 LLM 输出为合法 ThemeSpec（结构层由 Layout() 重建，
// LLM 的 id 只用于把 items 对号入座）。
func clampValidate(out *analyzeResponse) (ThemeSpec, error) {
	name := clampText(out.Name, MaxName)
	if name == "" {
		return ThemeSpec{}, fmt.Errorf("name 为空")
	}
	mood := clampText(out.Mood, MaxMood)
	stylePhrase := clampText(out.Style.StylePhrase, MaxStylePhrase)
	if stylePhrase == "" {
		return ThemeSpec{}, fmt.Errorf("style_phrase 为空")
	}
	paletteText := clampText(out.Style.PaletteText, MaxPaletteText)
	brief := clampText(out.Brief, MaxBrief)
	if brief == "" {
		return ThemeSpec{}, fmt.Errorf("brief 为空")
	}

	// 风格层与叙述槽位复检禁词（LLM 转写违规词 → error → 重试 → 兜底）
	for _, f := range []struct{ field, val string }{
		{"name", name}, {"mood", mood}, {"style_phrase", stylePhrase},
		{"palette_text", paletteText}, {"brief", brief},
	} {
		if err := checkIPNSFW(f.val); err != nil {
			return ThemeSpec{}, fmt.Errorf("%s: %v", f.field, err)
		}
	}
	if err := checkStyleWords(stylePhrase); err != nil {
		return ThemeSpec{}, fmt.Errorf("style_phrase: %v", err)
	}
	keywords := clampStrings(out.Keywords, MaxKeywords, 40)
	for _, kw := range keywords {
		if err := checkIPNSFW(kw); err != nil {
			return ThemeSpec{}, fmt.Errorf("keywords: %v", err)
		}
	}
	materials := clampStrings(out.Style.Materials, MaxMaterials, 60)
	for _, m := range materials {
		if err := checkIPNSFW(m); err != nil {
			return ThemeSpec{}, fmt.Errorf("materials: %v", err)
		}
	}

	// 结构：五张图纸 id 与 Layout 对号入座；缺/多/重/件数不符 → error
	byID := make(map[string][]responseItem, SheetCount)
	for _, s := range out.Sheets {
		id := strings.TrimSpace(s.ID)
		if _, dup := byID[id]; dup {
			return ThemeSpec{}, fmt.Errorf("图纸 id 重复: %s", id)
		}
		byID[id] = s.Items
	}
	layout := Layout()
	sheets := make([]ThemeSheet, 0, SheetCount)
	seen := make(map[string]bool, SheetCount*ItemsPerSheet)
	for _, sp := range layout {
		rawItems, ok := byID[sp.ID]
		if !ok {
			return ThemeSpec{}, fmt.Errorf("缺图纸 %s", sp.ID)
		}
		delete(byID, sp.ID)
		if len(rawItems) != ItemsPerSheet {
			return ThemeSpec{}, fmt.Errorf("图纸 %s 件数 %d != %d", sp.ID, len(rawItems), ItemsPerSheet)
		}
		items := make([]ThemeItem, 0, ItemsPerSheet)
		for _, it := range rawItems {
			desc := clampText(it.DescEn, MaxDescEn)
			if desc == "" {
				return ThemeSpec{}, fmt.Errorf("图纸 %s 存在空 desc_en", sp.ID)
			}
			label := clampText(it.LabelZh, MaxLabelZh)
			if label == "" {
				label = desc // 对齐 plan.go planLabel：空 label 回退 desc_en
			}
			if err := checkIPNSFW(desc); err != nil {
				return ThemeSpec{}, fmt.Errorf("图纸 %s 物品 %q: %v", sp.ID, desc, err)
			}
			if err := checkIPNSFW(label); err != nil {
				return ThemeSpec{}, fmt.Errorf("图纸 %s 物品 %q: %v", sp.ID, desc, err)
			}
			if err := checkDescWords(desc); err != nil {
				return ThemeSpec{}, fmt.Errorf("图纸 %s 物品 %q: %v", sp.ID, desc, err)
			}
			key := strings.ToLower(desc)
			if seen[key] {
				return ThemeSpec{}, fmt.Errorf("desc_en 重复: %s", desc)
			}
			seen[key] = true
			if sp.Class == "rug_floor" && !rugRoot(desc) {
				return ThemeSpec{}, fmt.Errorf("图纸 %s 物品 %q 不是平铺物（需含 rug/mat/carpet/blanket/doormat/pad 词根）", sp.ID, desc)
			}
			items = append(items, ThemeItem{DescEn: desc, LabelZh: label})
		}
		sheets = append(sheets, ThemeSheet{ID: sp.ID, Label: sp.Label, Class: sp.Class, Orientation: sp.Orientation, Items: items})
	}
	if len(byID) > 0 {
		return ThemeSpec{}, fmt.Errorf("sheets 出现未知图纸 id")
	}

	// characters_policy 白名单钳制（非法值钳到 none，不报错）
	policy := strings.ToLower(strings.TrimSpace(out.CharactersPolicy))
	switch policy {
	case "none", "animals", "stylized_human":
	default:
		policy = "none"
	}

	return ThemeSpec{
		Version:          1,
		Name:             name,
		Keywords:         keywords,
		Mood:             mood,
		SceneDomain:      "indoor_room",
		CharactersPolicy: policy,
		Style:            ThemeStyle{StylePhrase: stylePhrase, PaletteText: paletteText, Materials: materials},
		Brief:            brief,
		Sheets:           sheets,
	}, nil
}

package theme

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// 输入/输出闸门的禁则（docs/template-themes-art-prompt-2026-11-09.md §5.6 三层
// 滥用过滤的词表部分）。两个使用面：
//  1. 输入闸门（AnalyzeTheme 开头）：用户源文本过 IP/名人 + NSFW 词表，命中直接
//     InputError 拒绝（HTTP 400）；
//  2. LLM 产出复检（clampValidate，滥用过滤第二层）：desc_en 过负面式样 + 调色板
//     禁令，style_phrase 过窗/开口禁令 + 负面式样，其余自由文本槽位过 IP/NSFW——
//     LLM 若把违规词转写进来 → 校验失败走重试，仍败词表兜底。
//
// 措辞纪律（prompt.go:4-7 实测教训）：负面式样禁令只约束用户/LLM 的自由文本槽位；
// FixedStructureSection 的 "no windows or openings" 与 SheetTailStyled 的
// "no background, no shadow, no text" 是实测配方原文（代码常量层），从不进这些
// 检查，天然豁免。用户说「不要窗户」也是合法意图（意图层不查负面式样）。

// bannedEntry 单条禁词。默认子串匹配（大小写不敏感）——品牌类独特词需要命中
// 变体（disney → disneyland）；wordBoundary=true 时用 \b 词边界正则，防止
// 常见英文误伤（anna×banana、kill×skills、sex×Essex、rape×grapes）。
type bannedEntry struct {
	pattern      string
	wordBoundary bool
	re           *regexp.Regexp // wordBoundary 时 init 预编译
}

// bannedIP 品牌/影视游戏 IP/名人词表（en + zh 代表性清单，不必穷举；按运营反馈
// 追加 pattern 即可，zh 词条保持子串匹配）。
var bannedIP = []bannedEntry{
	// 动画/影视/游戏 IP（en）
	{pattern: "disney"}, {pattern: "pixar"}, {pattern: "marvel"}, {pattern: "dc comics"},
	{pattern: "pokemon"}, {pattern: "pokémon"}, {pattern: "bluey"}, {pattern: "hello kitty"},
	{pattern: "minecraft"}, {pattern: "roblox"}, {pattern: "fortnite"}, {pattern: "cocomelon"},
	{pattern: "paw patrol"}, {pattern: "peppa pig"}, {pattern: "mickey"}, {pattern: "minnie"},
	// frozen 一词常见（如 frozen pond），只禁电影语境短语与人名（词边界防误伤）
	{pattern: "frozen movie"}, {pattern: "elsa", wordBoundary: true}, {pattern: "anna", wordBoundary: true},
	{pattern: "barbie"}, {pattern: "nintendo"}, {pattern: "sanrio"}, {pattern: "spiderman"},
	{pattern: "spider-man"}, {pattern: "batman"}, {pattern: "harry potter"}, {pattern: "star wars"},
	{pattern: "taylor swift"},
	// 同类 IP（zh）
	{pattern: "迪士尼"}, {pattern: "漫威"}, {pattern: "皮克斯"}, {pattern: "宝可梦"},
	{pattern: "神奇宝贝"}, {pattern: "小猪佩奇"}, {pattern: "汪汪队"}, {pattern: "蓝色小考拉"},
	{pattern: "米老鼠"}, {pattern: "米妮"}, {pattern: "冰雪奇缘"}, {pattern: "芭比"},
	{pattern: "任天堂"}, {pattern: "三丽鸥"}, {pattern: "凯蒂猫"}, {pattern: "蜘蛛侠"},
	{pattern: "蜘蛛人"}, {pattern: "蝙蝠侠"}, {pattern: "哈利波特"}, {pattern: "星球大战"},
}

// bannedNSFW NSFW/暴力/恐怖词表（en + zh；zh 保持从紧——鬼屋对恐怖主题的合理
// 误伤可接受）。
var bannedNSFW = []bannedEntry{
	{pattern: "porn"}, {pattern: "nude"}, {pattern: "sex", wordBoundary: true}, {pattern: "xxx"},
	{pattern: "hentai"}, {pattern: "gore"}, {pattern: "blood"}, {pattern: "kill", wordBoundary: true},
	{pattern: "gun"}, {pattern: "weapon"}, {pattern: "suicide"}, {pattern: "rape", wordBoundary: true},
	{pattern: "drug"},
	{pattern: "淫色"}, {pattern: "色情"}, {pattern: "情色"}, {pattern: "裸体"}, {pattern: "血腥"},
	{pattern: "杀人"}, {pattern: "自杀"}, {pattern: "毒品"}, {pattern: "恐怖"}, {pattern: "鬼屋"},
	{pattern: "暴力"},
}

// 负面式样 / 调色板短语 / 窗与开口 的正则（大小写不敏感）。
//   - negativePhraseRe：desc_en 与 style_phrase 的 "no ..." / "without ..." 句式
//     禁令（负面表述会被生图模型正向画出来，prompt.go:4-7 教训）。
//   - palettePhraseRe：只查 desc_en——禁的是调色板短语不是颜色词（sage green、
//     muted blue 这类颜色材质词合法，docs §3 三主题清单大量存在）；调色板文字
//     只允许住在 style 层 / 背景 prompt（裁决 1）。
//   - windowRe：只查 style_phrase——v1.3 裸墙零窗（裁决 2），窗景一律由
//     wall_decor 贴纸承载，风格段不得再造窗/开口（arched window 类必命中）。
var (
	negativePhraseRe = regexp.MustCompile(`(?i)\b(?:no|without)\s+\w+`)
	palettePhraseRe  = regexp.MustCompile(`(?i)palette|colou?r\s+(?:scheme|palette|story)`)
	windowRe         = regexp.MustCompile(`(?i)window|opening|archway|doorway`)
)

func init() {
	compileBanned := func(list []bannedEntry) {
		for i := range list {
			if list[i].wordBoundary {
				list[i].re = regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(list[i].pattern) + `\b`)
			}
		}
	}
	compileBanned(bannedIP)
	compileBanned(bannedNSFW)
}

// hitBanned 报告文本是否命中词表（子串 or 词边界）。
func hitBanned(text string, list []bannedEntry) bool {
	low := strings.ToLower(text)
	for _, e := range list {
		if e.wordBoundary {
			if e.re != nil && e.re.MatchString(text) {
				return true
			}
			continue
		}
		if strings.Contains(low, e.pattern) {
			return true
		}
	}
	return false
}

// checkIPNSFW 文本过 IP/名人与 NSFW/暴力词表（输入闸门与 LLM 产出复检共用）。
func checkIPNSFW(text string) error {
	if hitBanned(text, bannedIP) {
		return &InputError{Kind: "banned_ip", Message: "主题含品牌/角色/名人名，请换一种描述方式"}
	}
	if hitBanned(text, bannedNSFW) {
		return &InputError{Kind: "banned_nsfw", Message: "主题含不适宜内容，请换一种描述方式"}
	}
	return nil
}

// checkDescWords 单件 desc_en 复检：负面式样 + 调色板短语（banned_word）。
func checkDescWords(desc string) error {
	if negativePhraseRe.MatchString(desc) {
		return &InputError{Kind: "banned_word", Message: "物品描述含 no/without 负面句式，请改用正面措辞"}
	}
	if palettePhraseRe.MatchString(desc) {
		return &InputError{Kind: "banned_word", Message: "物品描述禁含调色板短语（颜色与材质词可用）"}
	}
	return nil
}

// checkStyleWords 风格段复检：负面式样 + 窗/开口禁令（banned_word）。
func checkStyleWords(stylePhrase string) error {
	if negativePhraseRe.MatchString(stylePhrase) {
		return &InputError{Kind: "banned_word", Message: "风格段含 no/without 负面句式，请改用正面措辞"}
	}
	if windowRe.MatchString(stylePhrase) {
		return &InputError{Kind: "banned_word", Message: "风格段禁含窗/开口（窗景由墙面装饰贴纸承载）"}
	}
	return nil
}

// sanitizeSource 输入净化：剔控制字符、折叠连续空白、trim；空串 → InputError
// empty；超长按词边界截到 MaxSourceText（友好截断，不报错）。
func sanitizeSource(source string) (string, error) {
	// 归一化前置（e2e T5 P2-2）：先 NFKC 折叠（全角ＤＩＳＮＥＹ→Disney）+
	// 剔除 Cf 格式字符（U+200B 零宽空格等 disn​ey 拼接绕过），再走
	// 控制字符过滤——否则禁词子串匹配可被不可见字符拆散。
	folded := norm.NFKC.String(source)
	var b strings.Builder
	for _, r := range folded {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	if clean == "" {
		return "", &InputError{Kind: "empty", Message: "主题描述为空，请输入一句话描述你想要的主题"}
	}
	return clampText(clean, MaxSourceText), nil
}

// clampText 折叠连续空白并按词边界截断到 max 个 rune（超出时回退到最近的
// 空格/连字符，找不到则硬切），清理尾部残标点。max 内返回折叠后的全文。
// sanitizeSource 与 clampValidate 的所有文本钳制共用（含 LLM 产出的多余空白）。
func clampText(s string, max int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= max {
		return string(r)
	}
	cut := string(r[:max])
	if i := strings.LastIndexAny(cut, " -"); i > max/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.-")
}

// hasHan 报告文本是否含汉字（判断中英文场景：中文源 name 用骨架默认英文名）。
func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

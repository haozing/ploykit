package theme

import "strings"

// 词表兜底骨架：LLM 通道不可用（nil）或连续 PlanRetries 校验失败时的确定性产物。
// 四套骨架各 5 张 × 6 件，全部通过 clampValidate 同款纪律（布局取 Layout()、
// sheet5 全平铺词、desc_en 无负面式样/调色板短语、style_phrase 无窗词、全局去重）。
//
// 数据来源：
//   - nativity/gingerbread/dino：docs/template-themes-art-prompt-2026-11-09.md §3
//     的 30 件清单照抄英文 desc_en（个别 sheet5 件为过 rug 平铺词硬校验做了最小
//     改写），label_zh 为本文件补齐；style 层按 docs §3 各主题风格段整理（v1.3
//     去窗化：风格段不含窗/开口，窗景由 sheet3 wall_decor 件承载）。
//   - cabin：assets/templates/room_shell_B/template.json 的 sheets items 直接
//     取用（真实资产；改资产需同步本表）。
//
// 骨架 id 匹配：themeLexicon 关键词（zh/en，子串不区分大小写）→ 骨架；未命中
// 默认 cabin。

// themeLexicon 关键词 → 骨架 id（顺序即匹配优先级；可按需扩充）。
var themeLexicon = []struct {
	id       string
	keywords []string
}{
	{"nativity", []string{"nativity", "manger", "jesus", "bethlehem", "诞生", "马厩", "马槽", "圣诞马槽", "伯利恒", "降生"}},
	{"gingerbread", []string{"gingerbread", "candy house", "姜饼", "糖果", "饼干屋", "圣诞厨房"}},
	{"dino", []string{"dinosaur", "dino", "jurassic", "恐龙", "侏罗纪"}},
}

// matchThemeID 按词表匹配骨架 id；未命中返回默认 cabin。
func matchThemeID(clean string) string {
	low := strings.ToLower(clean)
	for _, t := range themeLexicon {
		for _, kw := range t.keywords {
			if strings.Contains(low, strings.ToLower(kw)) {
				return t.id
			}
		}
	}
	return "cabin"
}

// fallbackSkeleton 一套兜底骨架（结构层由 Layout() 供给，这里只存自由文本槽位）。
type fallbackSkeleton struct {
	id               string
	name             string
	keywords         []string
	mood             string
	charactersPolicy string // none | animals | stylized_human
	stylePhrase      string // 无窗/开口、无负面式样
	paletteText      string
	materials        []string
	brief            string
	items            [SheetCount][ItemsPerSheet]ThemeItem // 编译期钉死 5×6
}

var fallbackSkeletons = map[string]fallbackSkeleton{
	"nativity": {
		id:               "nativity",
		name:             "Nativity Stable Sticker Scene",
		keywords:         []string{"nativity stable", "manger scene", "christmas story", "bethlehem star", "holy family", "bible animals"},
		mood:             "Reverent warmth, quiet starlit night, gentle storybook calm",
		charactersPolicy: "stylized_human",
		stylePhrase: "weathered vertical wooden plank walls framed by thick timber beams, tamped earth floor " +
			"scattered with soft golden straw, warm honey-brown wood, cream and golden straw tones with deep " +
			"midnight blue night sky and starlight gold accents",
		paletteText: "warm honey-brown wood, cream and golden straw tones with deep midnight blue and starlight gold accents",
		materials:   []string{"weathered wood", "tamped earth", "golden straw", "wool cloth", "clay pottery", "wrought iron"},
		brief:       "A humble nativity stable interior with wooden furniture, the Holy Family, farm animals and golden straw, told in cozy storybook style.",
		items: [SheetCount][ItemsPerSheet]ThemeItem{
			{
				{DescEn: "wooden hay rack filled with fresh straw", LabelZh: "鲜草干草架"},
				{DescEn: "rustic water trough on wooden stand", LabelZh: "木架水槽"},
				{DescEn: "wooden storage chest with metal bands", LabelZh: "铁箍储物木箱"},
				{DescEn: "long wooden bench with plank seat", LabelZh: "木板面长凳"},
				{DescEn: "wooden ladder with evenly spaced rungs", LabelZh: "等距横档木梯"},
				{DescEn: "neat stack of split firewood", LabelZh: "整齐柴火堆"},
			},
			{
				{DescEn: "wooden work table with clay jugs", LabelZh: "陶壶木工作台"},
				{DescEn: "antique wooden spinning wheel", LabelZh: "古董木纺车"},
				{DescEn: "rustic cabinet with two woven doors", LabelZh: "编织门乡村柜"},
				{DescEn: "wooden barrel with wooden lid", LabelZh: "木盖木桶"},
				{DescEn: "three-legged milking stool", LabelZh: "三脚挤奶凳"},
				{DescEn: "three small gift chests with lids", LabelZh: "三只带盖礼盒"},
			},
			{
				{DescEn: "radiant Star of Bethlehem with long golden rays", LabelZh: "长光芒伯利恒之星"},
				{DescEn: "arched stable window opening onto a deep midnight blue night sky with tiny stars", LabelZh: "拱形马厩星空窗"},
				{DescEn: "woven straw wreath with red ribbon", LabelZh: "红丝带草编花环"},
				{DescEn: "dried palm branch arrangement", LabelZh: "干棕枝摆件"},
				{DescEn: "clay oil lamp wall sconce with small flame", LabelZh: "小火苗陶油灯壁座"},
				{DescEn: "hanging oil lantern with warm glow", LabelZh: "暖光吊灯"},
			},
			{
				{DescEn: "young woman Mary kneeling in a blue robe with white veil, hands gently folded", LabelZh: "跪姿蓝袍马利亚"},
				{DescEn: "bearded Joseph standing in a brown robe, one hand resting on a wooden staff", LabelZh: "扶杖棕袍约瑟"},
				{DescEn: "newborn baby Jesus sleeping in a wooden manger filled with fresh straw, swaddled snugly in a white cloth", LabelZh: "马槽安睡圣婴"},
				{DescEn: "fluffy white lamb sitting on small hay patch", LabelZh: "干草上的白羊"},
				{DescEn: "gray donkey standing with gentle eyes", LabelZh: "温顺灰驴"},
				{DescEn: "brown ox standing with curved horns", LabelZh: "弯角棕牛"},
			},
			{
				{DescEn: "round golden straw hay mat", LabelZh: "圆形金草垫"},
				{DescEn: "round woven straw mat", LabelZh: "圆形编织草席"},
				{DescEn: "fringed wool blanket lying flat", LabelZh: "平铺流苏羊毛毯"},
				{DescEn: "scattered straw rug patch with tiny star shapes", LabelZh: "星点稻草小毯"},
				{DescEn: "striped earth tone floor rug", LabelZh: "大地色条纹地垫"},
				{DescEn: "round braided rug in muted blue and cream", LabelZh: "蓝奶油辫纹圆毯"},
			},
		},
	},
	"gingerbread": {
		id:               "gingerbread",
		name:             "Gingerbread House Sticker Scene",
		keywords:         []string{"gingerbread house", "candy kitchen", "christmas baking", "sugar cookie", "peppermint", "holiday sweets"},
		mood:             "Sweet playful holiday cheer, cozy bakery warmth",
		charactersPolicy: "none",
		stylePhrase: "warm brown baked gingerbread brick walls with white royal icing mortar lines and small piped " +
			"icing icicles along the top edges, large square graham cracker tile floor with fine white icing seams " +
			"and a light dusting of powdered sugar snow, warm gingerbread brown and cream white with soft mint red " +
			"and green candy accents",
		paletteText: "warm gingerbread brown and cream white with soft mint red and green candy accents",
		materials:   []string{"baked gingerbread cookie", "royal icing", "hard candy", "gumdrop", "wafer", "pretzel", "chocolate"},
		brief:       "The interior of a gingerbread candy house with baked cookie furniture, royal icing trim and peppermint sweets in storybook style.",
		items: [SheetCount][ItemsPerSheet]ThemeItem{
			{
				{DescEn: "gingerbread brick oven with white icing mortar lines", LabelZh: "糖霜勾缝姜饼烤炉"},
				{DescEn: "tall gingerbread cupboard with candy cane handles", LabelZh: "拐杖糖柄姜饼高柜"},
				{DescEn: "gingerbread bench with marshmallow cushion", LabelZh: "棉花糖坐垫姜饼凳"},
				{DescEn: "wafer cookie wardrobe with piped icing trim", LabelZh: "裱花威化衣柜"},
				{DescEn: "chocolate bar side cabinet with gumdrop knobs", LabelZh: "软糖钮巧克力柜"},
				{DescEn: "round gumdrop stool with sugar dusted top", LabelZh: "糖粉圆糖墩凳"},
			},
			{
				{DescEn: "gingerbread writing desk with scalloped icing trim", LabelZh: "扇贝糖霜姜饼书桌"},
				{DescEn: "low candy jar cupboard with round gumdrop knobs", LabelZh: "圆糖钮糖果矮柜"},
				{DescEn: "waffle cookie nightstand with one drawer", LabelZh: "单抽华夫床头柜"},
				{DescEn: "pretzel rod chair with twisted armrests", LabelZh: "麻花扶手脆饼椅"},
				{DescEn: "shortbread pantry cupboard with piped icing edges", LabelZh: "裱花边黄油饼干橱柜"},
				{DescEn: "peppermint candy side table with candy stick legs", LabelZh: "糖棍腿薄荷边几"},
			},
			{
				{DescEn: "candy cane framed oval mirror", LabelZh: "拐杖糖框椭圆镜"},
				{DescEn: "gingerbread man wall plaque with icing bow", LabelZh: "糖霜领结姜饼人挂饰"},
				{DescEn: "peppermint swirl wall clock", LabelZh: "薄荷旋纹挂钟"},
				{DescEn: "wreath of gumdrops and holly leaves", LabelZh: "软糖冬青花环"},
				{DescEn: "arched gingerbread window with peppermint candy panes and a snowy forest view", LabelZh: "薄荷糖雪林拱窗"},
				{DescEn: "garland of gumdrops and candy dots", LabelZh: "糖果串挂饰"},
			},
			{
				{DescEn: "gingerbread man cookie with icing buttons and a smile", LabelZh: "微笑糖扣姜饼人"},
				{DescEn: "teapot with a candy cane handle", LabelZh: "拐杖糖柄茶壶"},
				{DescEn: "hot cocoa pot with marshmallows", LabelZh: "棉花糖热可可壶"},
				{DescEn: "glass jar filled with gumdrops", LabelZh: "满罐软糖"},
				{DescEn: "peppermint lollipop in a small pot", LabelZh: "小盆薄荷棒棒糖"},
				{DescEn: "stack of frosted sugar cookies", LabelZh: "糖霜饼干堆"},
			},
			{
				{DescEn: "round peppermint swirl rug", LabelZh: "薄荷旋纹圆毯"},
				{DescEn: "braided licorice rope rug", LabelZh: "甘草绳编圆毯"},
				{DescEn: "chocolate bar patchwork rug", LabelZh: "巧克力拼块地毯"},
				{DescEn: "icing snow doormat with a piped border", LabelZh: "裱花边糖雪门垫"},
				{DescEn: "wafer cookie checkered rug", LabelZh: "威化格纹地毯"},
				{DescEn: "round rug with a gumdrop dot pattern", LabelZh: "软糖圆点圆毯"},
			},
		},
	},
	"dino": {
		id:               "dino",
		name:             "Dino Kids Room Sticker Scene",
		keywords:         []string{"dinosaur kids room", "dino stickers", "friendly brontosaurus", "prehistoric play", "sage green room", "kids decor"},
		mood:             "Friendly curious kid energy, cheerful prehistoric play",
		charactersPolicy: "animals",
		stylePhrase: "soft sage green walls with a gentle low contrast painted mural of a smiling chubby " +
			"brontosaurus among simple fern leaves, a playful trail of small green dinosaur footprints walking " +
			"along the bottom edge of the wall, warm oak plank floor, soft sage green, sand and warm wood tones " +
			"with sky blue and lava orange accents",
		paletteText: "soft sage green, sand and warm wood tones with sky blue and lava orange accents",
		materials:   []string{"painted wood", "sage green fabric", "plush fleece", "felt", "terracotta", "paper"},
		brief:       "A friendly dinosaur theme kids room with wooden furniture, plush dinos, fern decor and sage green tones.",
		items: [SheetCount][ItemsPerSheet]ThemeItem{
			{
				{DescEn: "wooden bed with dinosaur footprint quilt", LabelZh: "恐龙脚印被木床"},
				{DescEn: "low bookshelf filled with dinosaur picture books", LabelZh: "恐龙绘本矮书架"},
				{DescEn: "tall wardrobe with painted fern leaves", LabelZh: "蕨叶彩绘大衣柜"},
				{DescEn: "rounded egg chair in sage green fabric", LabelZh: "鼠尾草绿蛋形椅"},
				{DescEn: "wooden toy chest with a brontosaurus cutout", LabelZh: "雷龙镂空玩具箱"},
				{DescEn: "wooden bench with a plush dinosaur cushion", LabelZh: "恐龙绒垫木长凳"},
			},
			{
				{DescEn: "wooden writing desk with a dinosaur drawing", LabelZh: "恐龙涂鸦写字台"},
				{DescEn: "low cupboard with sage green doors", LabelZh: "绿门矮柜"},
				{DescEn: "small nightstand with an egg-shaped knob", LabelZh: "蛋形钮床头柜"},
				{DescEn: "wooden chair with a plush stegosaurus cushion", LabelZh: "剑龙绒垫木椅"},
				{DescEn: "open toy shelf with wooden dinosaur figures", LabelZh: "木恐龙玩偶开放架"},
				{DescEn: "wooden stool with carved dino feet", LabelZh: "恐龙脚雕花木凳"},
			},
			{
				{DescEn: "framed painting of friendly dinosaurs", LabelZh: "友好恐龙装饰画"},
				{DescEn: "round wall clock with a green dino face", LabelZh: "绿恐龙脸挂钟"},
				{DescEn: "hanging pterodactyl mobile with felt wings", LabelZh: "不织布翼龙吊饰"},
				{DescEn: "wall decal trail of green dinosaur footprints", LabelZh: "恐龙脚印墙贴小径"},
				{DescEn: "small wall shelf with three dino eggs", LabelZh: "三恐龙蛋小壁架"},
				{DescEn: "arched window with a green fern hills view in a warm wood frame", LabelZh: "暖木框蕨丘拱窗"},
			},
			{
				{DescEn: "chubby plush brontosaurus with a smiling face", LabelZh: "微笑胖雷龙玩偶"},
				{DescEn: "hatching dinosaur egg lamp with a baby dino", LabelZh: "破壳恐龙蛋夜灯"},
				{DescEn: "small volcano lava lamp with orange bubbles", LabelZh: "橙泡小火山灯"},
				{DescEn: "potted fern plant in a terracotta pot", LabelZh: "陶盆蕨类绿植"},
				{DescEn: "woven basket with wooden dinosaur toys", LabelZh: "木恐龙玩具编织篮"},
				{DescEn: "stack of dinosaur picture books", LabelZh: "恐龙绘本堆"},
			},
			{
				{DescEn: "round woven rug with a dinosaur footprint border", LabelZh: "恐龙脚印边圆毯"},
				{DescEn: "giant footprint shaped rug in moss green", LabelZh: "苔绿大脚印地毯"},
				{DescEn: "round plush shag rug in sage green", LabelZh: "绿色长毛圆毯"},
				{DescEn: "play mat with a prehistoric jungle and volcano print", LabelZh: "史前丛林游戏垫"},
				{DescEn: "oval rug with a fern leaf pattern", LabelZh: "蕨叶纹椭圆毯"},
				{DescEn: "checkered rug in sage and sand tones", LabelZh: "绿沙格纹地毯"},
			},
		},
	},
	"cabin": {
		id:               "cabin",
		name:             "Warm Cabin Sticker Scene",
		keywords:         []string{"warm cabin", "cozy home", "storybook interior", "wooden furniture", "classic room", "hygge"},
		mood:             "Cozy calm home comfort, warm lamplight evenings",
		charactersPolicy: "none",
		stylePhrase: "warm honey-brown wooden plank walls with soft cream plaster patches, a warm oak plank " +
			"floor and gentle golden lamplight, classic cozy storybook cabin mood",
		paletteText: "warm honey brown and cream",
		materials:   []string{"oak wood", "cream plaster", "wool", "cotton", "clay pottery", "dried plants"},
		brief:       "A classic warm cabin room with wooden furniture, soft textiles and homely props in cozy storybook style.",
		items: [SheetCount][ItemsPerSheet]ThemeItem{
			// assets/templates/room_shell_B/template.json sheets items 直接取用
			{
				{DescEn: "wooden bed with patchwork quilt", LabelZh: "拼布被木床"},
				{DescEn: "bookshelf filled with books", LabelZh: "满架书架"},
				{DescEn: "tall wardrobe with two doors", LabelZh: "双门大衣柜"},
				{DescEn: "dresser with oval mirror", LabelZh: "椭圆镜梳妆台"},
				{DescEn: "coat rack stand", LabelZh: "立式衣帽架"},
				{DescEn: "wooden bench with cushion", LabelZh: "软垫木长凳"},
			},
			{
				{DescEn: "wooden writing desk with drawers", LabelZh: "抽屉写字台"},
				{DescEn: "low cupboard with two doors", LabelZh: "双门矮柜"},
				{DescEn: "small nightstand with a drawer", LabelZh: "单抽床头柜"},
				{DescEn: "wooden chair with straight back", LabelZh: "直背木椅"},
				{DescEn: "tall shoe rack with tiers", LabelZh: "多层鞋架"},
				{DescEn: "sewing table with fabric basket", LabelZh: "带布篮缝纫桌"},
			},
			{
				{DescEn: "framed landscape painting", LabelZh: "风景装饰画"},
				{DescEn: "round wooden wall clock", LabelZh: "圆形木挂钟"},
				{DescEn: "oval wall mirror with frame", LabelZh: "框式椭圆壁镜"},
				{DescEn: "woven wall tapestry", LabelZh: "编织壁毯"},
				{DescEn: "small wall shelf with brackets", LabelZh: "托架小壁架"},
				{DescEn: "dried flower wreath", LabelZh: "干花花环"},
			},
			{
				{DescEn: "potted plant in clay pot", LabelZh: "陶盆绿植"},
				{DescEn: "woven basket with handles", LabelZh: "提手编织篮"},
				{DescEn: "classic teddy bear with bow", LabelZh: "蝴蝶结泰迪熊"},
				{DescEn: "tall vase with dried flowers", LabelZh: "干花高瓶"},
				{DescEn: "small wooden stool", LabelZh: "小木凳"},
				{DescEn: "stack of old books", LabelZh: "旧书堆"},
			},
			{
				{DescEn: "round woven straw rug", LabelZh: "圆形编织草毯"},
				{DescEn: "striped cotton rug", LabelZh: "条纹棉毯"},
				{DescEn: "round plush shag rug", LabelZh: "圆形长毛绒毯"},
				{DescEn: "plain doormat with border", LabelZh: "镶边门垫"},
				{DescEn: "rug with diamond pattern", LabelZh: "菱纹地毯"},
				{DescEn: "checkered wool rug", LabelZh: "格纹羊毛毯"},
			},
		},
	},
}

// fallbackSpec 由净化后的源文本构造兜底 ThemeSpec（Fallback=true）。
// name/brief 与源文本的关系：中文源（含汉字）name 用骨架默认英文名、brief 放
// 净化后的用户原文；英文源 name 直接用净化文本（词边界截到 MaxName）。
func fallbackSpec(clean string) ThemeSpec {
	sk := fallbackSkeletons[matchThemeID(clean)]
	layout := Layout()
	sheets := make([]ThemeSheet, SheetCount)
	for i, sp := range layout {
		items := make([]ThemeItem, ItemsPerSheet)
		copy(items, sk.items[i][:])
		sheets[i] = ThemeSheet{ID: sp.ID, Label: sp.Label, Class: sp.Class, Orientation: sp.Orientation, Items: items}
	}
	spec := ThemeSpec{
		Version:          1,
		Name:             sk.name,
		Keywords:         append([]string(nil), sk.keywords...),
		Mood:             sk.mood,
		SceneDomain:      "indoor_room",
		CharactersPolicy: sk.charactersPolicy,
		Style: ThemeStyle{
			StylePhrase: sk.stylePhrase,
			PaletteText: sk.paletteText,
			Materials:   append([]string(nil), sk.materials...),
		},
		Brief:    sk.brief,
		Sheets:   sheets,
		Fallback: true,
	}
	if hasHan(clean) {
		spec.Brief = clampText(clean, MaxBrief)
	} else {
		spec.Name = clampText(clean, MaxName)
		spec.Brief = clampText(clean, MaxBrief)
	}
	return spec
}

package videoapp_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"
)

// plan Task 11 Step 3：六个内置版式经注册定义输出与 template.Apply 逐元素
// 一致（ID/类型/Role/文本/颜色/几何/窗口），旧输出不变。
func TestBuiltinLayoutParity(t *testing.T) {
	ctx := context.Background()
	layouts := videoapp.NewLayoutRegistry()
	for _, def := range template.BuiltinLayoutDefinitions() {
		require.NoError(t, layouts.Register(def))
	}
	layouts.Seal()

	themes := []string{"ink", "midnight"}
	for _, theme := range themes {
		for _, key := range []string{"cover", "listicle", "feature", "chart", "quote", "endcard"} {
			t.Run(theme+"/"+key, func(t *testing.T) {
				th, ok := template.GetTheme(theme)
				require.True(t, ok)
				tpl, ok := template.Get(key)
				require.True(t, ok)
				card := parityCard(key)
				want, err := template.Apply(tpl, th, card, 1, 2, [2]int{1, 90})
				require.NoError(t, err)

				// 从模板输出反向构建 spec（adopt 同款 content bag + 角色），
				// 再经 LowerScene 降低，逐元素对比。
				spec := videoapp.SceneSpec{
					SchemaVersion: videoapp.SceneSpecSchemaVersion,
					Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
					Style:         &videoapp.StyleProfile{Name: theme},
				}
				for i := range want {
					se, cerr := template.SceneElementFromElement(&want[i])
					require.NoError(t, cerr)
					spec.Elements = append(spec.Elements, se)
				}
				elements := videoapp.NewElementRegistry()
				elements.Seal()
				got, err := videoapp.LowerScene(ctx, spec, elements, layouts, nil, "ws", nil)
				require.NoError(t, err)
				require.Len(t, got.Elements, len(want), "element count must match")
				for i := range want {
					gotEl, wantEl := got.Elements[i], want[i]
					require.Equal(t, wantEl.ID, gotEl.ID, "element %d ID", i)
					require.Equal(t, wantEl.Type, gotEl.Type, "element %d type", i)
					require.Equal(t, wantEl.Role, gotEl.Role, "element %d role", i)
					require.Equal(t, wantEl.Text, gotEl.Text, "element %d text", i)
					require.Equal(t, wantEl.Color, gotEl.Color, "element %d color", i)
					require.Equal(t, wantEl.FontSize, gotEl.FontSize, "element %d fontSize", i)
					require.Equal(t, wantEl.X, gotEl.X, "element %d x", i)
					require.Equal(t, wantEl.Y, gotEl.Y, "element %d y", i)
					require.Equal(t, wantEl.W, gotEl.W, "element %d w", i)
					require.Equal(t, wantEl.H, gotEl.H, "element %d h", i)
					require.Equal(t, wantEl.Z, gotEl.Z, "element %d z", i)
				}
			})
		}
	}
}

// parityCard 是六版式 parity 的输入卡（无图素材：feature 纯文本路径）。
func parityCard(key string) template.Card {
	switch key {
	case "cover":
		return template.Card{Role: key, Title: "大标题文案", Body: "副标题说明"}
	case "listicle":
		return template.Card{Role: key, Title: "清单标题", Items: []string{"第一条内容", "第二条内容", "第三条内容"}}
	case "feature":
		return template.Card{Role: key, Title: "特性标题", Body: "特性正文说明文字"}
	case "chart":
		return template.Card{Role: key, Title: "数据图表", Items: []string{"类目一", "类目二", "类目三"}, Body: "类目一:12,类目二:24,类目三:18"}
	case "quote":
		return template.Card{Role: key, Title: "张三", Body: "引用的名言内容"}
	case "endcard":
		return template.Card{Role: key, Title: "谢谢观看", Body: "关注频道"}
	}
	return template.Card{Role: key}
}

var _ = json.Marshal // keep encoding/json referenced for future assertions

package sticker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- 引擎假件（纯内存，不碰 DB/磁盘）----
//
// 确定性技巧：测试通过 Hooks.Prompt 把「面/张」编进 prompt，gen 假件把它转成
// 临时路径，cutter 假件从路径反查面/张——绕开三面并行带来的调用序不确定性。

type fakeGen struct {
	// onCall(n, prompt, dedupeKey) 决定第 n 次调用（全局序）的返回；nil = 全部成功。
	onCall func(n int, prompt, dedupeKey string) (string, error)
	keys   Keys
	mu     sync.Mutex
	n      int
}

func (f *fakeGen) GenerateSheet(_ context.Context, prompt string, _ []string, dedupeKey string) (string, error) {
	f.keys.Add(dedupeKey)
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	if f.onCall != nil {
		return f.onCall(n, prompt, dedupeKey)
	}
	return genPath(prompt, dedupeKey), nil
}

func (f *fakeGen) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

// DedupeKeys 返回收到的断点键序列（「重 roll 传新键」断言用）。
func (f *fakeGen) DedupeKeys() []string { return f.keys.All() }

// genPath 由 prompt/dedupeKey 推导假件路径：单件补采（dedupeKey 形如
// "T1:floor:single10"）→ /tmp/single/<face>/<idx>.png（parseSheetPath 反查为
// sheet 0）；宫格 → /tmp/<face>/<sheet>.png。
func genPath(prompt, dedupeKey string) string {
	if face, idx, ok := parseSingleKey(dedupeKey); ok {
		return "/tmp/single/" + face + "/" + idx + ".png"
	}
	return sheetPath(prompt)
}

// parseSingleKey 解析单件补采断点键（task:face:singleNN → face, NN）。
func parseSingleKey(key string) (face, idx string, ok bool) {
	parts := strings.Split(key, ":")
	if len(parts) != 3 || !strings.HasPrefix(parts[2], "single") {
		return "", "", false
	}
	return parts[1], strings.TrimPrefix(parts[2], "single"), true
}

type fakeCut struct {
	// onCut(face, sheet, expected, attempt) 决定一张宫格的切件结果；nil = 全成。
	onCut func(face string, sheet, expected, attempt int) ([]CutSticker, error)
	seen  map[string]int
	mu    sync.Mutex
}

func (f *fakeCut) CutSheet(pngPath string, expected int) ([]CutSticker, error) {
	f.mu.Lock()
	if f.seen == nil {
		f.seen = map[string]int{}
	}
	f.seen[pngPath]++
	attempt := f.seen[pngPath]
	f.mu.Unlock()
	face, sheet := parseSheetPath(pngPath)
	if f.onCut != nil {
		return f.onCut(face, sheet, expected, attempt)
	}
	return pieces(expected), nil
}

func pieces(n int) []CutSticker {
	if n < 0 {
		n = 0
	}
	out := make([]CutSticker, n)
	for i := range out {
		out[i] = CutSticker{PNG: []byte(fmt.Sprintf("png-%d", i)), Wpx: 120}
	}
	return out
}

type fakeDocs struct{ calls int }

func (f *fakeDocs) BuildProjectDoc(manifestJSON, _ []byte) ([]byte, error) {
	f.calls++
	return append([]byte("doc:"), manifestJSON...), nil
}

// sheetPrompt 把「面/张」编进 prompt（引擎并发模型下的确定性锚点）。
func sheetPrompt() func(face string, sheetNo, expected int, items []string) string {
	return func(face string, sheetNo, _ int, _ []string) string {
		return "sheet:" + face + "/" + strconv.Itoa(sheetNo)
	}
}

func sheetPath(prompt string) string { return "/tmp/" + strings.TrimPrefix(prompt, "sheet:") + ".png" }

func parseSheetPath(path string) (face string, sheet int) {
	s := strings.TrimSuffix(strings.TrimPrefix(path, "/tmp/"), ".png")
	if rest, ok := strings.CutPrefix(s, "single/"); ok {
		// 单件补采路径：sheet 0（区别于宫格 1..4），face 取自断点键。
		if face, _, ok2 := strings.Cut(rest, "/"); ok2 {
			return face, 0
		}
		return "", 0
	}
	parts := strings.SplitN(s, "/", 2)
	if len(parts) != 2 {
		return "", 0
	}
	n, _ := strconv.Atoi(parts[1])
	return parts[0], n
}

// recorder 收集引擎全部副作用，供断言（三面并行写入，需加锁）。
type recorder struct {
	mu       sync.Mutex
	events   []Event
	sheets   []SheetSnapshot
	slots    map[string]SlotResult
	files    map[string]string // slotKey → file URL
	finals   []RunOutcome
	trace    []string // 全局事件序：emit:<type> / finalize:<status>（P1-3 时序断言）
	finalErr error    // 非空 = Finalize 钩子返回该错误
	cnd      func() bool
}

func newRecorder() *recorder {
	return &recorder{slots: map[string]SlotResult{}, files: map[string]string{}}
}

func (r *recorder) hooks() EngineHooks {
	return EngineHooks{
		Canceled: func() bool { return r.cnd != nil && r.cnd() },
		Emit: func(ev Event) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.events = append(r.events, ev)
			r.trace = append(r.trace, "emit:"+ev.Type)
		},
		Sheet: func(s SheetSnapshot) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.sheets = append(r.sheets, s)
		},
		Slot: func(sr SlotResult) (string, string, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.slots[slotKey(sr.Face, sr.Index)] = sr
			if !sr.OK {
				return "", "", nil
			}
			file := "/api/v1/generations/T1/stickers/" + slotID(sr.Face, sr.Index) + ".png"
			r.files[slotKey(sr.Face, sr.Index)] = file
			return file, "/uploads/gen/T1/thumbs/" + slotID(sr.Face, sr.Index) + ".png", nil
		},
		Finalize: func(out RunOutcome) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.finals = append(r.finals, out)
			r.trace = append(r.trace, "finalize:"+out.Status)
			return r.finalErr
		},
	}
}

func (r *recorder) eventsOf(typ string) []Event {
	var out []Event
	for _, ev := range r.events {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

func testInput() RunInput {
	return RunInput{
		TaskID:       "T1",
		WorkspaceID:  "ws",
		StyleID:      "storybook-warm",
		Template:     Template{ID: "room_shell_B", Name: "暖色小屋"},
		TemplateJSON: []byte(`{"id":"room_shell_B"}`),
		Slots:        map[string]int{FaceLeft: 18, FaceRight: 18, FaceFloor: 18},
	}
}

func runEngine(t *testing.T, g SheetGenerator, c StickerCutter, in RunInput) (RunOutcome, *recorder) {
	t.Helper()
	rec := newRecorder()
	e := &Engine{
		Gen: g, Cutter: c, Docs: &fakeDocs{},
		Hooks:  rec.hooks(),
		URLFor: testPublicURL, // 与 orchestrator.publicURL 同映射（P1-1 域内路由）
	}
	e.Hooks.Prompt = sheetPrompt()
	out, err := e.Run(context.Background(), in)
	require.NoError(t, err)
	return out, rec
}

// testPublicURL 镜像 orchestrator.publicURL 的 key→URL 映射（gen/ 产物走
// 域内鉴权路由，其余留 /uploads/）。
func testPublicURL(key string) string {
	if rest, ok := strings.CutPrefix(key, "gen/"); ok {
		if taskID, sub, ok2 := strings.Cut(rest, "/"); ok2 {
			switch {
			case sub == "manifest.json":
				return "/api/v1/generations/" + taskID + "/manifest.json"
			case sub == "project_doc.json":
				return "/api/v1/generations/" + taskID + "/project_doc.json"
			case strings.HasPrefix(sub, "stickers/"):
				return "/api/v1/generations/" + taskID + "/" + sub
			}
		}
	}
	return "/uploads/" + key
}

func faceOrder(face string) int {
	for i, f := range FaceNames {
		if f == face {
			return i
		}
	}
	return -1
}

// faceDoneOf 按面名取 face_done 事件（三面并行，事件到达顺序不保证）。
func faceDoneOf(rec *recorder, face string) Event {
	for _, ev := range rec.eventsOf(EvFaceDone) {
		if ev.Fields["face"] == face {
			return ev
		}
	}
	return Event{}
}

// ---- 全路径覆盖 ----

func TestEngineDonePath(t *testing.T) {
	g := &fakeGen{}
	c := &fakeCut{}
	out, rec := runEngine(t, g, c, testInput())

	assert.Equal(t, StatusDone, out.Status)
	assert.False(t, out.Capped)
	assert.Equal(t, 54, out.OK)
	assert.Equal(t, 54, out.Total)
	assert.Equal(t, MainChainCalls, out.TotalCalls, "主链 12 次，零重试")
	assert.Equal(t, MainChainCalls, g.calls())
	assert.Len(t, c.seen, MainChainCalls, "每张恰切一次")

	// manifest：54 槽位全 ok，id/anchor/mountType/wpx 契约（§6）
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	assert.Equal(t, "T1", m.TaskID)
	assert.Equal(t, StatusDone, m.Status)
	require.Len(t, m.Stickers, 54)
	for _, face := range FaceNames {
		for idx := 1; idx <= 18; idx++ {
			s := m.Stickers[faceOrder(face)*18+idx-1]
			assert.Equal(t, slotID(face, idx), s.ID)
			assert.Equal(t, StickerOK, s.Status)
			assert.Nil(t, s.MissingReason)
			assert.Equal(t, [2]float64{0.5, 1}, s.Anchor)
			assert.Equal(t, "billboard", s.RenderMode)
			if face == FaceFloor {
				assert.Equal(t, "floor_decor", s.MountType)
			} else {
				assert.Equal(t, "wall_decor", s.MountType)
			}
			assert.Equal(t, 120, s.Wpx)
			assert.Equal(t, "/api/v1/generations/T1/stickers/"+slotID(face, idx)+".png", s.File)
		}
	}
	assert.Equal(t, "/api/v1/generations/T1/manifest.json", out.ManifestURL)
	assert.Equal(t, "/api/v1/generations/T1/project_doc.json", out.ProjectDocURL)
	assert.NotEmpty(t, out.ProjectDoc, "终态应产出 ProjectDoc")

	// 事件序与 payload（§5.6）
	require.NotEmpty(t, rec.events)
	assert.Equal(t, EvTaskStarted, rec.events[0].Type)
	assert.Equal(t, "storybook-warm", rec.events[0].Fields["styleId"])
	started := rec.eventsOf(EvFaceStarted)
	require.Len(t, started, MainChainCalls)
	sheetSeen := map[int]int{}
	for _, ev := range started {
		assert.Equal(t, 1, ev.Fields["attempt"])
		sheetSeen[ev.Fields["sheet"].(int)]++
	}
	for s := 1; s <= SheetsPerFace; s++ {
		assert.Equal(t, 3, sheetSeen[s], "face_started 应带 sheet %d（三面各一）", s)
	}
	assert.Len(t, rec.eventsOf(EvStickerDone), 54)
	done := rec.eventsOf(EvFaceDone)
	require.Len(t, done, 3)
	for _, ev := range done {
		assert.Equal(t, 18, ev.Fields["ok"])
		assert.Empty(t, ev.Fields["missing"])
	}
	// cutting 迁移先于 done；task_done payload 带 url（§5.6）
	cutIdx, doneIdx := -1, -1
	for i, ev := range rec.events {
		switch ev.Type {
		case EvTaskCutting:
			cutIdx = i
		case EvTaskDone:
			doneIdx = i
		}
	}
	require.NotEqual(t, -1, cutIdx)
	require.NotEqual(t, -1, doneIdx)
	assert.Less(t, cutIdx, doneIdx)
	td := rec.eventsOf(EvTaskDone)[0]
	assert.Equal(t, StatusDone, td.Fields["status"])
	assert.Equal(t, "/api/v1/generations/T1/project_doc.json", td.Fields["projectDocUrl"])
	assert.Equal(t, "/api/v1/generations/T1/manifest.json", td.Fields["manifestUrl"])

	// finalize 恰一次
	require.Len(t, rec.finals, 1)
	assert.Equal(t, StatusDone, rec.finals[0].Status)
}

func TestEnginePartialByCountMismatch(t *testing.T) {
	// floor 面第 2 张（槽位 7..10）永远少 2 件：重试预算耗尽后 salvage；
	// 补采单件也切不出（sheet==0）→ 缺槽保持 count_mismatch → partial。
	c := &fakeCut{onCut: func(face string, sheet, expected, attempt int) ([]CutSticker, error) {
		if face == FaceFloor && sheet == 0 {
			return nil, ErrCountMismatch // 单件补采失败
		}
		if face == FaceFloor && sheet == 2 {
			return pieces(expected - 2), ErrCountMismatch
		}
		return pieces(expected), nil
	}}
	g := &fakeGen{}
	out, rec := runEngine(t, g, c, testInput())

	assert.Equal(t, StatusPartial, out.Status)
	assert.False(t, out.Capped)
	assert.Equal(t, 52, out.OK)
	assert.Equal(t, MainChainCalls+2+2, out.TotalCalls, "floor/sheet2 走 2 次重试 + 2 次单件补采（补采失败）")

	// 重 roll 每次传新 dedupeKey（审计 A 探针：新键不复用旧图）。
	keys := g.DedupeKeys()
	assert.Contains(t, keys, "T1:floor:s2:a1")
	assert.Contains(t, keys, "T1:floor:s2:a2")
	assert.Contains(t, keys, "T1:floor:s2:a3")
	assert.Contains(t, keys, "T1:floor:single09", "count_mismatch 缺槽走单件补采键")

	fd := faceDoneOf(rec, FaceFloor)
	require.NotNil(t, fd)
	assert.ElementsMatch(t, []string{"floor-09", "floor-10"}, fd.Fields["missing"])

	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	nMissing := 0
	for _, s := range m.Stickers {
		if s.Status == StickerMissing {
			nMissing++
			require.NotNil(t, s.MissingReason)
			assert.Equal(t, MissingCountMismatch, *s.MissingReason)
		}
	}
	assert.Equal(t, 2, nMissing)
	// task_done 的 partial 分支（§5.6：status "done"|"partial"）
	td := rec.eventsOf(EvTaskDone)
	require.Len(t, td, 1)
	assert.Equal(t, StatusPartial, td[0].Fields["status"])
}

func TestEngineSingleTopUpFillsGaps(t *testing.T) {
	// floor 面第 2 张首切少 1 件且重 roll 仍少 1 件：salvage 收 3 件，预算末尾
	// 单件补采（BuildSinglePrompt 键 singleNN）补上第 4 件 → 全量 done。
	c := &fakeCut{onCut: func(face string, sheet, expected, attempt int) ([]CutSticker, error) {
		if face == FaceFloor && sheet == 2 {
			return pieces(expected - 1), ErrCountMismatch
		}
		return pieces(expected), nil
	}}
	out, _ := runEngine(t, &fakeGen{}, c, testInput())

	assert.Equal(t, StatusDone, out.Status)
	assert.Equal(t, 54, out.OK)
	assert.Equal(t, MainChainCalls+2+1, out.TotalCalls, "floor/sheet2 两次重 roll + 1 次单件补采")
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	for _, s := range m.Stickers {
		assert.Equal(t, StickerOK, s.Status, "slot %s", s.ID)
	}
}

func TestEngineTaskDoneAfterFinalize(t *testing.T) {
	// P1-3：task_done 事件在 finalize（manifest/行落库）成功之后才 emit。
	out, rec := runEngine(t, &fakeGen{}, &fakeCut{}, testInput())
	require.Equal(t, StatusDone, out.Status)
	rec.mu.Lock()
	trace := append([]string{}, rec.trace...)
	rec.mu.Unlock()
	finIdx, doneIdx := -1, -1
	for i, step := range trace {
		switch {
		case strings.HasPrefix(step, "finalize:"):
			finIdx = i
		case step == "emit:"+EvTaskDone:
			doneIdx = i
		}
	}
	require.NotEqual(t, -1, finIdx)
	require.NotEqual(t, -1, doneIdx)
	assert.Less(t, finIdx, doneIdx, "trace=%v", trace)
}

func TestEngineNoTerminalEventWhenFinalizeFails(t *testing.T) {
	// finalize 失败（行落库失败）→ 不发终态事件（清扫重投后再发）。
	rec := newRecorder()
	rec.finalErr = errors.New("db write failed")
	e := &Engine{Gen: &fakeGen{}, Cutter: &fakeCut{}, Docs: &fakeDocs{}, Hooks: rec.hooks()}
	e.Hooks.Prompt = sheetPrompt()
	out, err := e.Run(context.Background(), testInput())
	require.NoError(t, err)
	require.Equal(t, StatusDone, out.Status)
	for _, ev := range rec.eventsOf(EvTaskDone) {
		t.Fatalf("finalize 失败不应发 task_done: %+v", ev)
	}
	assert.Len(t, rec.finals, 1)
}

func TestEngineRetryThenSuccess(t *testing.T) {
	// 每面 sheet1 首切件数不符、重切成功：预算每面 +2 内 → 全量 done。
	c := &fakeCut{onCut: func(face string, sheet, expected, attempt int) ([]CutSticker, error) {
		if sheet == 1 && attempt == 1 {
			return pieces(expected), ErrCountMismatch
		}
		return pieces(expected), nil
	}}
	out, rec := runEngine(t, &fakeGen{}, c, testInput())

	assert.Equal(t, StatusDone, out.Status)
	assert.Equal(t, MainChainCalls+FacesCount, out.TotalCalls, "12 主链 + 3 次重试")
	assert.Equal(t, 54, out.OK)
	for _, face := range FaceNames {
		fd := faceDoneOf(rec, face)
		require.NotNil(t, fd)
		assert.Equal(t, 6, fd.Fields["regenerated"], "每面重试补上 sheet1 的 6 件")
	}
}

func TestEngineRetryBudgetPerFace(t *testing.T) {
	// 每张首切都件数不符：面预算 +2 → sheet1/2 重试成功，sheet3/4 重试被拒
	// → salvage 首切产出（expected-1 件）。
	// 全任务 12 主链 + 6 重试 = 18 次顶满且仍缺槽 → failed(capped)。
	c := &fakeCut{onCut: func(face string, sheet, expected, attempt int) ([]CutSticker, error) {
		if attempt == 1 {
			return pieces(expected - 1), ErrCountMismatch
		}
		return pieces(expected), nil
	}}
	out, rec := runEngine(t, &fakeGen{}, c, testInput())

	assert.Equal(t, TotalCallCap, out.TotalCalls, "12 主链 + 每面 2 重试 = 18 次熔断线")
	assert.True(t, out.Capped)
	assert.Equal(t, StatusFailed, out.Status)
	// 每面：sheet1 重试成功 6 件 + sheet2 重试成功 4 件 + sheet3/4 salvage 各 3 件 = 16。
	assert.Equal(t, 48, out.OK)
	totalMissing := 0
	for _, face := range FaceNames {
		fd := faceDoneOf(rec, face)
		require.NotNil(t, fd)
		assert.Equal(t, 16, fd.Fields["ok"])
		totalMissing += len(fd.Fields["missing"].([]string))
	}
	assert.Equal(t, 6, totalMissing)
	failed := rec.eventsOf(EvTaskFailed)
	require.Len(t, failed, 1)
	assert.Equal(t, "capped", failed[0].Fields["reason"])
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	assert.True(t, m.Capped)
	assert.NotEmpty(t, m.Errors)
}

func TestEngineFailedAllFaces(t *testing.T) {
	// 非重试错误（ctx.DeadlineExceeded 语义）→ 不吃重试预算 → 12 次后全灭。
	g := &fakeGen{onCall: func(n int, prompt, dedupeKey string) (string, error) {
		return "", fmt.Errorf("wrap: %w", context.DeadlineExceeded)
	}}
	out, rec := runEngine(t, g, &fakeCut{}, testInput())

	assert.Equal(t, StatusFailed, out.Status)
	assert.False(t, out.Capped, "12 次 < 18，不熔断")
	assert.Equal(t, MainChainCalls, out.TotalCalls)
	assert.Equal(t, 0, out.OK)
	failed := rec.eventsOf(EvTaskFailed)
	require.Len(t, failed, 1)
	assert.Equal(t, "all_faces_failed", failed[0].Fields["reason"])
	assert.Equal(t, false, failed[0].Fields["retriable"])
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	assert.Equal(t, StatusFailed, m.Status)
	require.Len(t, m.Stickers, 54)
	for _, s := range m.Stickers {
		require.NotNil(t, s.MissingReason)
		assert.Equal(t, MissingGenFailed, *s.MissingReason)
	}
}

func TestEngineCappedAt18Calls(t *testing.T) {
	// 每张都失败且可重试：12 主链 + 6 重试 = 18 次顶满 → failed(capped)。
	g := &fakeGen{onCall: func(n int, prompt, dedupeKey string) (string, error) {
		return "", errors.New("upstream 500")
	}}
	out, _ := runEngine(t, g, &fakeCut{}, testInput())

	assert.Equal(t, TotalCallCap, out.TotalCalls, "硬上限 18 次熔断（12 主链 + 6 重试）")
	assert.True(t, out.Capped)
	assert.Equal(t, StatusFailed, out.Status)
	assert.Equal(t, 0, out.OK)

	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	assert.True(t, m.Capped)
	assert.Equal(t, StatusFailed, m.Status)
	assert.NotEmpty(t, m.Errors)
	assert.Contains(t, m.Errors[0], "capped")
}

func TestEngineCancelBeforeStart(t *testing.T) {
	rec := newRecorder()
	rec.cnd = func() bool { return true }
	e := &Engine{
		Gen: &fakeGen{}, Cutter: &fakeCut{}, Docs: &fakeDocs{},
		Hooks:  rec.hooks(),
		URLFor: func(key string) string { return "/" + key },
	}
	e.Hooks.Prompt = sheetPrompt()
	out, err := e.Run(context.Background(), testInput())
	require.NoError(t, err)
	assert.Equal(t, StatusCanceled, out.Status)
	assert.Equal(t, 0, out.TotalCalls)
	assert.Nil(t, out.Manifest, "取消不产出 manifest")
	assert.Len(t, rec.eventsOf(EvTaskCanceled), 1)
	require.Len(t, rec.finals, 1)
	assert.Equal(t, StatusCanceled, rec.finals[0].Status)
}

func TestEngineCancelMidFlight(t *testing.T) {
	// 各面跑完第 1 张后取消：后续张边界放弃（不再发起新调用）。
	var mu sync.Mutex
	calls := 0
	rec := newRecorder()
	rec.cnd = func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls >= 3
	}
	g := &fakeGen{onCall: func(n int, prompt, dedupeKey string) (string, error) {
		mu.Lock()
		calls = n
		mu.Unlock()
		return sheetPath(prompt), nil
	}}
	e := &Engine{
		Gen: g, Cutter: &fakeCut{}, Docs: &fakeDocs{},
		Hooks:  rec.hooks(),
		URLFor: func(key string) string { return "/" + key },
	}
	e.Hooks.Prompt = sheetPrompt()
	out, err := e.Run(context.Background(), testInput())
	require.NoError(t, err)
	assert.Equal(t, StatusCanceled, out.Status)
	assert.LessOrEqual(t, out.TotalCalls, 6, "取消后不再新增调用")
	assert.Len(t, rec.eventsOf(EvTaskCanceled), 1)
	assert.Nil(t, out.Manifest)
}

func TestEngineResumeSkipsDoneSheets(t *testing.T) {
	// 断点续跑：left 面 4 张全 done（槽位沿用既有落库），right 面 sheet1 done。
	existing := map[string]ExistingSlot{}
	for idx := 1; idx <= 18; idx++ {
		existing[slotKey(FaceLeft, idx)] = ExistingSlot{OK: true, File: "/uploads/old-left.png", Thumb: "/t.png", Wpx: 99}
	}
	for idx := 1; idx <= 6; idx++ {
		existing[slotKey(FaceRight, idx)] = ExistingSlot{OK: true, File: "/uploads/old-right.png", Thumb: "/t.png", Wpx: 99}
	}
	in := testInput()
	in.Existing = existing

	out, _ := runEngine(t, &fakeGen{}, &fakeCut{}, in)

	assert.Equal(t, StatusDone, out.Status)
	assert.Equal(t, 7, out.TotalCalls, "只重跑 right 3 张 + floor 4 张（防重复计费）")
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	assert.Equal(t, 99, m.Stickers[0].Wpx, "既有槽位沿用落库 wpx")
	assert.Equal(t, "/uploads/old-left.png", m.Stickers[0].File)
}

func TestEngineSmallTemplate(t *testing.T) {
	// 6 槽模板：每面只跑 sheet1（1 次调用），manifest 只含 18 槽。
	in := testInput()
	in.Slots = map[string]int{FaceLeft: 6, FaceRight: 6, FaceFloor: 6}
	out, _ := runEngine(t, &fakeGen{}, &fakeCut{}, in)
	assert.Equal(t, StatusDone, out.Status)
	assert.Equal(t, FacesCount, out.TotalCalls)
	assert.Equal(t, 18, out.OK)
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	require.Len(t, m.Stickers, 18)
}

func TestEnginePromptCarriesFaceAndSheet(t *testing.T) {
	// prompt 由编排器拼装：物件清单 + 面/张信息到达 gen。
	var mu sync.Mutex
	got := map[string]bool{}
	g := &fakeGen{onCall: func(n int, prompt, dedupeKey string) (string, error) {
		mu.Lock()
		got[prompt] = true
		mu.Unlock()
		return sheetPath(prompt), nil
	}}
	in := testInput()
	in.Template.Items = map[string][]string{FaceLeft: {"wooden bed", "round rug"}}
	runEngine(t, g, &fakeCut{}, in)
	assert.Len(t, got, MainChainCalls)
	for _, face := range FaceNames {
		for sheet := 1; sheet <= SheetsPerFace; sheet++ {
			key := fmt.Sprintf("sheet:%s/%d", face, sheet)
			assert.True(t, got[key], "prompt 应覆盖 %s", key)
		}
	}
}

// ---- 图纸化模式（2026-11-11：Template.Sheets 5 张 × 6 件 = 30 件）----
//
// prompt 引擎内拼装（Hooks.Prompt 仅旧模式），确定性锚点换成 dedupeKey：
// fakeGen.onCall 把 task:<sheetID>:aN 映射为 /tmp/<sheetID>/<序号>.png，
// fakeCut.parseSheetPath 反查 face/sheet。

// sheetTestTemplate 从 fixture 注册器取图纸化模板（G2 契约的 5 张图纸形状）。
func sheetTestTemplate(t *testing.T) Template {
	t.Helper()
	tpl, ok := testRegistry().Get("sheet_room")
	require.True(t, ok, "fixture 图纸模板 sheet_room 应注册")
	return tpl
}

// sheetTestInput 图纸模式 RunInput（5 张 × 6 件 = 30 槽；Slots 仅旧模式消费）。
func sheetTestInput(t *testing.T) RunInput {
	in := testInput()
	in.Template = sheetTestTemplate(t)
	in.Slots = nil
	return in
}

// sheetNoByID 推 sheet.ID → generation_sheets.sheet 序号（1..5）。
func sheetNoByID(tpl Template) map[string]int {
	m := map[string]int{}
	for i, sp := range tpl.Sheets {
		m[sp.ID] = i + 1
	}
	return m
}

// sheetIDFromKey 解析图纸模式断点键（task:<sheetID>:aN → sheetID）。
func sheetIDFromKey(key string) string {
	parts := strings.SplitN(key, ":", 3)
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

// promptLog 记录每次调用的 prompt（按断点键索引，并发安全）。
type promptLog struct {
	mu    sync.Mutex
	byKey map[string]string
}

func (p *promptLog) record(key, promptText string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byKey == nil {
		p.byKey = map[string]string{}
	}
	p.byKey[key] = promptText
}

func (p *promptLog) of(key string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.byKey[key]
}

// refLogGen 包装 fakeGen 记录每次调用的参考图（断点键 → refs 快照）。
type refLogGen struct {
	inner *fakeGen
	mu    sync.Mutex
	refs  map[string][]string
}

func (f *refLogGen) GenerateSheet(ctx context.Context, promptText string, refImages []string, dedupeKey string) (string, error) {
	f.mu.Lock()
	if f.refs == nil {
		f.refs = map[string][]string{}
	}
	f.refs[dedupeKey] = append([]string{}, refImages...)
	f.mu.Unlock()
	return f.inner.GenerateSheet(ctx, promptText, refImages, dedupeKey)
}

func (f *refLogGen) refsOf(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.refs[key]...)
}

// sheetModeGen 图纸模式 fakeGen：记录 prompt 并给出可反查的宫格路径
// （单件补采键映射 /tmp/single/<sheetID>/<idx>.png，parseSingleKey 兼容）。
func sheetModeGen(tpl Template, log *promptLog) func(n int, prompt, dedupeKey string) (string, error) {
	byID := sheetNoByID(tpl)
	return func(_ int, promptText, dedupeKey string) (string, error) {
		log.record(dedupeKey, promptText)
		if face, idx, ok := parseSingleKey(dedupeKey); ok {
			return "/tmp/single/" + face + "/" + idx + ".png", nil
		}
		id := sheetIDFromKey(dedupeKey)
		return fmt.Sprintf("/tmp/%s/%d.png", id, byID[id]), nil
	}
}

// resolvedSheetInput 模拟编排器 resolveSheetRefs：图纸 Refs 换成注册器解析的
// 绝对路径（双参考：白膜在前、彩图在后）。
func resolvedSheetInput(t *testing.T) RunInput {
	in := sheetTestInput(t)
	paths, ok := SheetRefPaths(in.Template, filepath.Join("testdata", "templates"), nil)
	require.True(t, ok)
	require.Len(t, paths, len(in.Template.Sheets))
	for i := range in.Template.Sheets {
		in.Template.Sheets[i].Refs = paths[i]
	}
	return in
}

func TestEngineSheetsDonePath(t *testing.T) {
	in := resolvedSheetInput(t)
	var log promptLog
	g := &fakeGen{onCall: sheetModeGen(in.Template, &log)}
	out, rec := runEngine(t, g, &fakeCut{}, in)

	assert.Equal(t, StatusDone, out.Status)
	assert.False(t, out.Capped)
	assert.Equal(t, 30, out.OK)
	assert.Equal(t, 30, out.Total)
	assert.Equal(t, 5, out.TotalCalls, "主链 5 次（5 张图纸 × 6 件），零重试")
	assert.Equal(t, 5, g.calls())

	// 断点键形状 = task:sheetID:attempt（图纸化契约）。
	keys := g.DedupeKeys()
	for _, sp := range in.Template.Sheets {
		assert.Contains(t, keys, "T1:"+sp.ID+":a1")
	}

	// manifest：30 条按图纸序展开，face=sheetID、类映射（§图纸化）。
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	require.Len(t, m.Stickers, 30)
	for i, sp := range in.Template.Sheets {
		for idx := 1; idx <= 6; idx++ {
			s := m.Stickers[i*6+idx-1]
			assert.Equal(t, fmt.Sprintf("%s-%02d", sp.ID, idx), s.ID, "sheet %s idx %d", sp.ID, idx)
			assert.Equal(t, sp.ID, s.Face, "face 应为 sheet.ID")
			assert.Equal(t, StickerOK, s.Status)
			assert.Equal(t, [2]float64{0.5, 1}, s.Anchor)
			switch sp.Class {
			case SheetClassRugFloor:
				assert.Equal(t, "decal", s.RenderMode)
				assert.Equal(t, "floor", s.MountType)
				// fake 切割件字节非真 PNG → aspect 未知 → UV 回基准值
				//（真 PNG 长宽比微调见 TestPngAspectFeedsDecalUV）。
				assert.Equal(t, 0.26, s.W)
				assert.Equal(t, 0.16, s.H)
			case SheetClassWallDecor:
				assert.Equal(t, "billboard", s.RenderMode)
				// docs/10 v2：识图命名时代去掉「墙饰·」假名前缀，现状逻辑回退
				// = 静态清单物品描述（真名）。
				assert.Equal(t, sp.Items[idx-1], s.Label, "wall_decor label 应为无前缀物品名: %q", s.Label)
			default:
				assert.Equal(t, "billboard", s.RenderMode)
				assert.Equal(t, "wall_decor", s.MountType)
				assert.Empty(t, s.Label)
			}
		}
	}
	assert.Equal(t, "/api/v1/generations/T1/manifest.json", out.ManifestURL)
	assert.NotEmpty(t, out.ProjectDoc)

	// 事件：face_started 5 次（face=sheetID、sheet=1..5）、face_done 5 次 ok=6。
	started := rec.eventsOf(EvFaceStarted)
	require.Len(t, started, 5)
	seen := map[string]int{}
	for _, ev := range started {
		seen[ev.Fields["face"].(string)] = ev.Fields["sheet"].(int)
	}
	byNo := sheetNoByID(in.Template)
	for _, sp := range in.Template.Sheets {
		assert.Equal(t, byNo[sp.ID], seen[sp.ID], "face_started payload face=%s", sp.ID)
	}
	done := rec.eventsOf(EvFaceDone)
	require.Len(t, done, 5)
	for _, ev := range done {
		assert.Equal(t, 6, ev.Fields["ok"])
		assert.Empty(t, ev.Fields["missing"])
	}
	assert.Len(t, rec.eventsOf(EvStickerDone), 30)
}

func TestEngineSheetsPromptSnapshot(t *testing.T) {
	// 每类 prompt 快照：清单 + 3×2 宫格 + 五朝向表注入 + wall_decor 挂墙措辞。
	in := sheetTestInput(t)
	var log promptLog
	g := &fakeGen{onCall: sheetModeGen(in.Template, &log)}
	runEngine(t, g, &fakeCut{}, in)

	p := log.of("T1:wall_left_furniture:a1")
	assert.Contains(t, p, "wooden bed with patchwork quilt")
	assert.Contains(t, p, "3 by 2 grid")
	assert.Contains(t, p, "Viewed from the front-right", "wall_left 朝向描述")

	p = log.of("T1:wall_right_furniture:a1")
	assert.Contains(t, p, "writing desk with drawers")
	assert.Contains(t, p, "Viewed from the front-left", "wall_right 朝向描述")

	p = log.of("T1:wall_decor:a1")
	assert.Contains(t, p, "rectangular landscape painting in wooden frame")
	assert.Contains(t, p, "drawn as hanging on the left wall", "wall_decor 追加挂墙措辞")

	p = log.of("T1:free_standing:a1")
	assert.Contains(t, p, "potted monstera plant")
	assert.Contains(t, p, "balanced three-quarter isometric view", "center 朝向描述")

	p = log.of("T1:rug_floor:a1")
	assert.Contains(t, p, "diamond pattern kilim rug")
	assert.Contains(t, p, "Seen from directly above as a flat diamond shape", "flat_top 正俯视描述")
}

func TestEngineSheetsRefsAreResolvedAbsPaths(t *testing.T) {
	// 双参考契约：GenerateSheet 收解析后的绝对路径，白膜在前、彩图在后。
	in := resolvedSheetInput(t)
	var log promptLog
	rg := &refLogGen{inner: &fakeGen{onCall: sheetModeGen(in.Template, &log)}}
	rec := newRecorder()
	e := &Engine{
		Gen: rg, Cutter: &fakeCut{}, Docs: &fakeDocs{},
		Hooks:  rec.hooks(),
		URLFor: testPublicURL,
	}
	e.Hooks.Prompt = sheetPrompt()
	out, err := e.Run(context.Background(), in)
	require.NoError(t, err)
	require.Equal(t, StatusDone, out.Status)

	orig, _ := testRegistry().Get(in.Template.ID) // 原始（相对 ref）模板——in 已解析过一次
	paths, ok := SheetRefPaths(orig, filepath.Join("testdata", "templates"), nil)
	require.True(t, ok)
	for i, sp := range in.Template.Sheets {
		got := rg.refsOf("T1:" + sp.ID + ":a1")
		assert.Equal(t, paths[i], got, "sheet %s 参考应与解析结果一致", sp.ID)
		for _, ref := range got {
			assert.True(t, filepath.IsAbs(ref), "参考应为绝对路径: %s", ref)
		}
	}
	// 地毯图纸用验收过的正俯视地毯 gen_fs_4 作彩图参考。
	assert.True(t, strings.HasSuffix(filepath.ToSlash(rg.refsOf("T1:rug_floor:a1")[1]), "gen_fs_4.png"))
}

func TestEngineSheetsCappedAt10Calls(t *testing.T) {
	// 每张都失败且可重试：5 主链 + 5 重试 = 10 次顶满 → failed(capped)。
	in := sheetTestInput(t)
	g := &fakeGen{onCall: func(n int, prompt, dedupeKey string) (string, error) {
		return "", errors.New("upstream 500")
	}}
	out, rec := runEngine(t, g, &fakeCut{}, in)

	assert.Equal(t, 10, out.TotalCalls, "5 主链 + 5 重试 = 10 次熔断线")
	assert.True(t, out.Capped)
	assert.Equal(t, StatusFailed, out.Status)
	assert.Equal(t, 0, out.OK)
	// 每张恰 a1/a2 两键（重试预算 1）。
	keys := g.DedupeKeys()
	for _, sp := range in.Template.Sheets {
		assert.Contains(t, keys, "T1:"+sp.ID+":a1")
		assert.Contains(t, keys, "T1:"+sp.ID+":a2")
	}
	failed := rec.eventsOf(EvTaskFailed)
	require.Len(t, failed, 1)
	assert.Equal(t, "capped", failed[0].Fields["reason"])
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	assert.True(t, m.Capped)
	assert.Contains(t, m.Errors[0], "capped at 10")
}

func TestEngineSheetsRetryOnceThenSalvage(t *testing.T) {
	// 每张首切/重切都少 1 件：每张重试预算 1 → salvage 5 件；预算烧满
	//（10 次）单件补采被拒 → 5 个 count_mismatch 缺槽 → failed(capped)。
	c := &fakeCut{onCut: func(face string, sheet, expected, attempt int) ([]CutSticker, error) {
		return pieces(expected - 1), ErrCountMismatch
	}}
	in := sheetTestInput(t)
	out, rec := runEngine(t, &fakeGen{}, c, in)

	assert.Equal(t, 10, out.TotalCalls, "5 主链 + 5 重试")
	assert.True(t, out.Capped)
	assert.Equal(t, 25, out.OK)
	fd := rec.eventsOf(EvFaceDone)
	require.Len(t, fd, 5)
	for _, ev := range fd {
		assert.Equal(t, 5, ev.Fields["ok"])
	}
}

func TestEngineSheetsSingleTopUpFillsGaps(t *testing.T) {
	// rug_floor 恒少 1 件：重试 1 次后 salvage 5 件，预算末尾单件补采
	//（orientation=flat_top）补齐第 6 件 → 全量 done。
	c := &fakeCut{onCut: func(face string, sheet, expected, attempt int) ([]CutSticker, error) {
		if face == "rug_floor" && sheet == 0 {
			return pieces(1), nil // 单件补采成功
		}
		if face == "rug_floor" {
			return pieces(expected - 1), ErrCountMismatch
		}
		return pieces(expected), nil
	}}
	in := sheetTestInput(t)
	var log promptLog
	g := &fakeGen{onCall: sheetModeGen(in.Template, &log)}
	out, _ := runEngine(t, g, c, in)

	assert.Equal(t, StatusDone, out.Status)
	assert.Equal(t, 30, out.OK)
	assert.Equal(t, 7, out.TotalCalls, "5 主链 + 1 重试 + 1 单件补采")
	keys := g.DedupeKeys()
	assert.Contains(t, keys, "T1:rug_floor:a2", "重试传新键")
	assert.Contains(t, keys, "T1:rug_floor:single06", "缺槽走单件补采键（face=sheetID）")
	// 单件补采 prompt 用图纸朝向（flat_top 正俯视）。
	assert.Contains(t, log.of("T1:rug_floor:single06"), "Seen from directly above as a flat diamond shape")
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	for _, s := range m.Stickers {
		assert.Equal(t, StickerOK, s.Status, "slot %s", s.ID)
	}
}

func TestEngineSheetsResumeSkipsDoneSheet(t *testing.T) {
	// 断点续跑：rug_floor 整张 done → 跳过不再调用（防重复计费），其余 4 张重跑。
	in := sheetTestInput(t)
	in.Existing = map[string]ExistingSlot{}
	for idx := 1; idx <= 6; idx++ {
		in.Existing[slotKey("rug_floor", idx)] = ExistingSlot{OK: true, File: "/uploads/old-rug.png", Thumb: "/t.png", Wpx: 77}
	}
	out, _ := runEngine(t, &fakeGen{}, &fakeCut{}, in)

	assert.Equal(t, StatusDone, out.Status)
	assert.Equal(t, 4, out.TotalCalls, "只重跑 4 张未完成图纸")
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	for _, s := range m.Stickers {
		if s.Face == "rug_floor" {
			assert.Equal(t, 77, s.Wpx, "既有槽位沿用落库 wpx")
			assert.Equal(t, "/uploads/old-rug.png", s.File)
			// 续跑件无 PNG 字节 → decal UV 回基准值。
			assert.Equal(t, 0.26, s.W)
			assert.Equal(t, 0.16, s.H)
		}
	}
}

func TestEngineSheetsFallbackToLegacyWithoutSheets(t *testing.T) {
	// 无 Sheets 的模板走旧三面逻辑（回退路径）：常量熔断线 18、12 主链；
	// 图纸模板熔断线 = 5+5 = 10。
	in := testInput()
	out, _ := runEngine(t, &fakeGen{}, &fakeCut{}, in)
	assert.Equal(t, StatusDone, out.Status)
	assert.Equal(t, MainChainCalls, out.TotalCalls)
	assert.Equal(t, TotalCallCap, callCapFor(in.Template), "旧模式回退常量 18")
	assert.Equal(t, 10, callCapFor(sheetTestTemplate(t)), "图纸模式熔断线 10")
}

func TestDecalUV(t *testing.T) {
	// 参考长宽比 0.26/0.16 → 恰还原基准（gesture.json asset_rug 条目）。
	w, h := decalUV(0.26 / 0.16)
	assert.InDelta(t, 0.26, w, 1e-9)
	assert.InDelta(t, 0.16, h, 1e-9)
	// 长图 w 大 h 小（等面积微调）。
	w, h = decalUV(3.2)
	assert.Greater(t, w, 0.26)
	assert.Less(t, h, 0.16)
	assert.InDelta(t, 0.26*0.16, w*h, 1e-9, "等面积锚")
	// 方图 w==h；未知 aspect 回基准。
	w, h = decalUV(1)
	assert.InDelta(t, w, h, 1e-9)
	w, h = decalUV(0)
	assert.Equal(t, 0.26, w)
	assert.Equal(t, 0.16, h)
}

func TestPngAspectFeedsDecalUV(t *testing.T) {
	// 真实 PNG 切割件：宽高比进入 decal UV 微调（长图 w 大 h 小）。
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 128, 32)) // aspect 4
	require.NoError(t, png.Encode(&buf, img))
	pngBytes := buf.Bytes()
	assert.InDelta(t, 4.0, pngAspect(pngBytes), 1e-9)

	c := &fakeCut{onCut: func(face string, sheet, expected, attempt int) ([]CutSticker, error) {
		if face == "rug_floor" {
			out := pieces(expected)
			for i := range out {
				out[i].PNG = append([]byte{}, pngBytes...) // 真实 PNG 字节
				out[i].Wpx = 128
			}
			return out, nil
		}
		return pieces(expected), nil
	}}
	in := sheetTestInput(t)
	var log promptLog
	out, _ := runEngine(t, &fakeGen{onCall: sheetModeGen(in.Template, &log)}, c, in)
	require.Equal(t, StatusDone, out.Status)
	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	w, h := decalUV(4)
	for _, s := range m.Stickers {
		if s.Face == "rug_floor" {
			assert.InDelta(t, w, s.W, 1e-9, "长图 decal w 应大于基准")
			assert.InDelta(t, h, s.H, 1e-9, "长图 decal h 应小于基准")
			assert.Greater(t, s.W, 0.26)
			assert.Less(t, s.H, 0.16)
		}
	}
}

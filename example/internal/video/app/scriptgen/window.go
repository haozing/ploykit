package scriptgen

import (
	"math"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"
)

// minCardSeconds 是每张卡的时间窗保底（秒）。末卡 CTA、纯标题短卡在
// 字符占比/词表映射下可能被压到个位数帧（真调抓出：endcard [299,300]
// 仅 1 帧），视觉上不可读。1.5s（45 帧 @30fps）扣除卡间交叉溶解的
// 12 帧后仍有 ≥33 帧的稳定阅读期。
const minCardSeconds = 1.5

// computeWindows 计算每张卡的元素时间窗口（GLOBAL-TIMELINE 帧钟，§7.0：
// frame = ceil(t × fps)）。窗口为含首含尾 [startFrame, endFrame]
// （template.Apply 把每个元素的 StartFrame/EndFrame 都设成该窗口）。
//
// 词表非空：卡片文本的字符权重在词表 token 总权重上做占比映射，端点换算
// 为帧（与 EstimateWords 的字数比例口径一致）；
// 词表为空：按字数比例在帧轴 [0, durationFrames] 上均匀切分。
//
// 保证：窗口单调、首窗起 0、末窗终 durationFrames、每窗宽度 ≥
// minCardSeconds 对应帧数（帧轴总量不足时按现有帧数尽力而为），且相邻
// 窗口按 fadeFrames 重叠构成卡间交叉溶解（见 crossfadeWindows——freefilm
// P1-3 之前是共享交界帧的硬切 + 串行淡入淡出，交界两侧各 12 帧 alpha
// 近 0，实测 10 秒 4 卡成片含 19 个近黑帧）。
func computeWindows(cards []template.Card, weights []int, words []videoapp.Word, fps, durationFrames int) [][2]int {
	n := len(cards)
	out := make([][2]int, n)
	if n == 0 {
		return out
	}
	total := 0
	for _, w := range weights {
		total += w
	}
	if total <= 0 {
		total = n
		for i := range weights {
			weights[i] = 1
		}
	}
	if len(words) > 0 {
		// 词表时间轴：卡片累计字符占比 → 词表 token 下标 → ceil 帧转换。
		tokenCount := len(words)
		tokenSum := 0
		for _, w := range words {
			c := runeWeight(w.Text)
			if c <= 0 {
				c = 1
			}
			tokenSum += c
		}
		if tokenSum <= 0 {
			tokenSum = tokenCount
		}
		acc := 0
		for i, cw := range weights {
			startChar := acc
			acc += cw
			endChar := acc
			si := charToTokenIndex(startChar, tokenSum, tokenCount)
			ei := charToTokenIndex(endChar-1, tokenSum, tokenCount)
			sf := int(math.Ceil(words[si].Start * float64(fps)))
			ef := int(math.Ceil(words[ei].End * float64(fps)))
			if ef <= sf {
				ef = sf + 1
			}
			out[i] = [2]int{sf, ef}
		}
	} else {
		// 无词表：字数比例均匀切分帧轴。
		acc := 0
		for i, cw := range weights {
			sf := durationFrames * acc / total
			acc += cw
			ef := durationFrames * acc / total
			if i == n-1 {
				ef = durationFrames
			}
			if ef <= sf {
				ef = sf + 1
			}
			out[i] = [2]int{sf, ef}
		}
	}
	floor := minCardFrames(fps)
	return crossfadeWindows(normalizeWindows(out, durationFrames, floor))
}

// crossfadeWindows 把相邻卡的时间窗从共享交界帧改为按 fadeFrames 重叠：
// 后卡 start 前移 fadeFrames，于是两卡在同一个 12 帧区间里同显——后卡的
// 演员入场与前卡的演员退场交叠，观众看到的是交叉溶解而不是硬切。
//
// 重叠本身不消除黑帧，露不露底取决于同显的两层是什么（渲染门禁实测）：
//   - 两个半透明的全幅 bg：合成不透明度是 a₁ + a₂(1−a₁)，不是 a₁+a₂。
//     各 50% 时只有 75%，缺的 25% 是黑画布——每次切换掉 59 luma。
//     所以 bg（舞台）不交叉：后卡 bg 淡入盖住前卡 bg，前卡 bg 保持不透明
//     直到窗口关闭（stageFade）。
//   - 两个演员层：它们坐在不透明的舞台上，自己的透明度不会露出画布，
//     可以放心交叉。
//
// （freefilm P1-3 修的是"串行淡入淡出之间必黑"，当时把 bg 也当成演员
// 交叉了，那个坑由渲染门禁在 2026-12-02 抓到。）
//
// 兼发条件：相邻两窗都宽于 1 帧（退化短窗保持 normalizeWindows 的共享
// 交界硬切）；前移量钳制为不超过 fadeFrames、且后窗起点仍严格在前窗起点
// 之后（起点序 = 文档序/z 序）。窗口只变宽（起点前移、终点不动），
// normalizeWindows 的保底/钳制结论全部保持成立。
func crossfadeWindows(ws [][2]int) [][2]int {
	for i := 1; i < len(ws); i++ {
		prev, cur := ws[i-1], ws[i]
		if cur[1]-cur[0] <= 1 || prev[1]-prev[0] <= 1 {
			continue
		}
		ov := fadeFrames
		if cur[0]-ov <= prev[0] {
			ov = cur[0] - prev[0] - 1
		}
		if ov > 0 {
			ws[i][0] -= ov
		}
	}
	return ws
}

// minCardFrames 把每卡保底秒数换算为帧数（ceil 口径，§7.0 时钟）。
func minCardFrames(fps int) int {
	if fps <= 0 {
		fps = 30
	}
	n := int(math.Ceil(minCardSeconds * float64(fps)))
	if n < 1 {
		n = 1
	}
	return n
}

// charToTokenIndex 把卡片累计字符量映射到词表 token 下标：占比 × 词表长度，
// 收敛到合法区间。比例映射（而非逐 token 累计游标）在卡片文本与词表 token
// 略有出入（标点折叠、bullet 重排）时仍给出单调、在界内的端点。
func charToTokenIndex(char, tokenSum, tokenCount int) int {
	if tokenCount <= 0 {
		return 0
	}
	if tokenSum <= 0 {
		return tokenCount - 1
	}
	idx := char * tokenCount / tokenSum
	if idx >= tokenCount {
		idx = tokenCount - 1
	}
	if idx < 0 {
		idx = 0
	}
	return idx
}

// normalizeWindows 收敛窗口序列到一组共享边界点 b[0..n]（窗口 i 为
// [b[i], b[i+1]]）：b[0]=0、b[n]=durationFrames、相邻窗口共享交界帧、
// 每窗宽度保底 floorFrames（在总帧数足够时前向/后向水印填充保证所有
// 窗口都 ≥ floorFrames），顺序单调且全部落在 [0, durationFrames]。
// endFrame == durationFrames 合法（窗口含尾，末帧可见），且任何窗口都
// 不会越过 durationFrames（旧实现的后置一致性扫尾会把末窗终点推到
// durationFrames 之外，或把长停顿词表下的短窗压成 1 帧）。
//
// 本函数产出的是共享交界帧的硬切布局；卡间交叉溶解由后置的
// crossfadeWindows 在此基础上把相邻窗口改为 fadeFrames 重叠（freefilm
// P1-3）。硬切布局仍是退化短窗（宽 ≤1 帧、windowFades 不发淡入淡出）
// 和交叉溶解钳制后的最终形态，交界帧语义见 builder 的半帧 ε hide set：
// hide set 落在 endFrame 帧后半帧处（seek(endFrame+1) 起隐藏），两窗重叠
// 期间两卡同显属交叉溶解的刻意行为（演员层交叉；舞台层见 stageFade）。
func normalizeWindows(ws [][2]int, durationFrames, floorFrames int) [][2]int {
	n := len(ws)
	if n == 0 {
		return ws
	}
	if durationFrames < 1 {
		durationFrames = 1
	}
	// Proposed boundary points: b[0]=0, b[n]=durationFrames; interior
	// boundaries start from the proposed window starts and are made strictly
	// increasing (>= 1 frame per window) while the timeline has room.
	b := make([]int, n+1)
	b[n] = durationFrames
	for i := 1; i < n; i++ {
		x := ws[i][0]
		if x < b[i-1] {
			x = b[i-1]
		}
		if x > durationFrames {
			x = durationFrames
		}
		b[i] = x
	}
	if durationFrames >= n {
		for i := 1; i < n; i++ {
			if b[i] <= b[i-1] {
				b[i] = b[i-1] + 1
			}
			hi := durationFrames - (n - i)
			if b[i] > hi {
				b[i] = hi
			}
		}
	}
	// Minimum-width floor via a forward then backward watermark pass:
	// forward pushes each boundary to at least prev+floor, backward pulls
	// them back from the fixed end so every window still keeps floor frames
	// (feasible whenever durationFrames >= n*floor).
	effFloor := floorFrames
	if effFloor < 1 {
		effFloor = 1
	}
	if effFloor*n > durationFrames {
		effFloor = durationFrames / n
	}
	if effFloor > 0 {
		for i := 1; i <= n; i++ {
			if b[i] < b[i-1]+effFloor {
				b[i] = b[i-1] + effFloor
			}
		}
		b[n] = durationFrames
		for i := n - 1; i >= 0; i-- {
			if b[i] > b[i+1]-effFloor {
				b[i] = b[i+1] - effFloor
			}
		}
	}
	// Final clamp: monotonic, within [0, durationFrames], fixed endpoints.
	for i := 0; i <= n; i++ {
		if b[i] < 0 {
			b[i] = 0
		}
		if b[i] > durationFrames {
			b[i] = durationFrames
		}
	}
	b[0] = 0
	b[n] = durationFrames
	for i := 1; i < n; i++ {
		if b[i] < b[i-1] {
			b[i] = b[i-1]
		}
	}
	for i := n - 1; i >= 1; i-- {
		if b[i] > b[i+1] {
			b[i] = b[i+1]
		}
	}
	for i := 0; i < n; i++ {
		ws[i] = [2]int{b[i], b[i+1]}
	}
	return ws
}

// fadeFrames 是窗口切换的淡入淡出时长（帧）。约 0.4s @30fps，
// 与 P0-2 案例库的入场淡入时长一致（10-12 帧量级）。
const fadeFrames = 12

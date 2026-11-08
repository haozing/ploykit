// 阶段追踪（用户裁决：日志必须能定位各段问题）。所有流水线阶段统一
// msg="sticker.stage.start/done/fail"，grep "sticker.stage" + stage= 即得
// 单任务全程时间线；done/fail 携带 dur_ms 与阶段产出（outcome/items/...）。
package sticker

import (
	"time"

	"log/slog"
)

// stageSpan 开始一个阶段追踪。返回的 done 在阶段结束 MUST 调用一次：
//
//	done := d.stageSpan(taskID, "S1_plan")
//	defer func() { done("outcome", outcome, "items", n) }()
func (d *Deps) stageSpan(taskID, stage string) func(fields ...any) {
	start := time.Now()
	log := d.log()
	log.Info("sticker.stage.start", "task_id", taskID, "stage", stage)
	return func(fields ...any) {
		log.Info("sticker.stage.done", append([]any{
			"task_id", taskID, "stage", stage, "dur_ms", time.Since(start).Milliseconds(),
		}, fields...)...)
	}
}

// stageFail 阶段失败打点（Warn 级，附错误与耗时）。
func (d *Deps) stageFail(taskID, stage string, dur time.Duration, err error, fields ...any) {
	d.log().Warn("sticker.stage.fail", append([]any{
		"task_id", taskID, "stage", stage, "dur_ms", dur.Milliseconds(), "err", err.Error(),
	}, fields...)...)
}

// stageLog 直接打一条阶段过程日志（Info）。
func (d *Deps) stageLog(taskID, stage, msg string, fields ...any) {
	d.log().Info("sticker.stage."+msg, append([]any{
		"task_id", taskID, "stage", stage,
	}, fields...)...)
}

var _ = slog.Default // 保持 slog 导入（log() 可能返回 *slog.Logger）

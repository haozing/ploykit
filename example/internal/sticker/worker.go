package sticker

import (
	"context"
	"runtime/debug"
	"sync"
	"time"

	"github.com/haozing/ploykit/platform/workers"
)

// 生成任务执行器（决策 D6）：ploykit workers 常驻 goroutine 池自管，
// **不进 River 队列**（River 仅做事件广播的桥，见 main.go 的 events 订阅）。
// 队列三层：DB status=pending 是真相（清扫兜底），channel 是加速器，
// running 集合防同进程双跑，taskSem 限并发（单任务数分钟，串行会饿死队列）。
//
// 认领租约（迁移 1010，审计 P1-4/P1-5）：sweep 统一经
// app.sticker_sweep_candidates 取候选——pending 恒在列；generating/cutting
// 仅租约过期/无主/本 worker（重启续跑）在列，杜绝双实例双跑双计费。

// maxConcurrentTasks 是同一进程内同时执行的任务数上限（每任务内三面并行）。
const maxConcurrentTasks = 2

// sweepLimit 是单轮清扫最多重投的任务数（与旧版一致）。
const sweepLimit = 50

// runningSet 是本进程正在执行的任务集合（sweep 与直投并发去重）。
type runningSet struct{ m sync.Map }

func (r *runningSet) tryAcquire(id string) bool {
	_, loaded := r.m.LoadOrStore(id, struct{}{})
	return !loaded
}

func (r *runningSet) release(id string) { r.m.Delete(id) }

// isRunning 报告任务是否正在本进程执行（sweep 跳过在跑任务，避免队列空转）。
func (r *runningSet) isRunning(id string) bool {
	_, ok := r.m.Load(id)
	return ok
}

// Worker 返回常驻生成 worker（main.go 里 wk.Add(d.Worker())）。
func (d *Deps) Worker() workers.Worker {
	d.ensure()
	return &generationWorker{d: d}
}

type generationWorker struct{ d *Deps }

func (w *generationWorker) Name() string { return "sticker_generation_worker" }

// Run 常驻循环：启动续跑扫描 → 消费队列（有界并发执行）→ 周期性清扫。
func (w *generationWorker) Run(ctx context.Context) error {
	w.d.ensure()
	w.d.sweep(ctx) // 启动续跑：pending + 本 worker 的崩溃租约 + 过期租约（断点续跑）
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case id := <-w.d.jobs:
			go func(id string) {
				select {
				case w.d.taskSem <- struct{}{}:
					defer func() { <-w.d.taskSem }()
					w.d.process(ctx, id)
				case <-ctx.Done():
				}
			}(id)
		case <-tick.C:
			w.d.sweep(ctx) // 周期清扫：pending + 租约过期的 generating/cutting 重投
		}
	}
}

// process 执行单个任务；panic 隔离（租约到期后由清扫重投），
// 保证 worker 池整体不被单个任务炸掉。
func (d *Deps) process(ctx context.Context, id string) {
	if !d.running.tryAcquire(id) {
		return
	}
	defer d.running.release(id)
	defer func() {
		if r := recover(); r != nil {
			d.log().Error("sticker: generation worker panic",
				"task_id", id, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	if err := d.runTask(ctx, id); err != nil {
		d.log().Warn("sticker: generation task failed, will retry on sweep",
			"task_id", id, "err", err)
	}
}

// sweep 把可认领任务重投队列（服务通道走迁移 1010 的 SECURITY DEFINER 函数，
// 非 BYPASSRLS 角色可用）：pending + 本 worker 的未过期租约（重启续跑）+
// 他例的过期租约（崩溃接管）。boot 与周期共用同一口径——租约就是双跑闸门。
func (d *Deps) sweep(ctx context.Context) {
	if d.Pool == nil {
		return
	}
	rows, err := d.Pool.Query(ctx,
		`SELECT id FROM app.sticker_sweep_candidates($1, $2, $3)`,
		d.workerID(), d.claimLease(), sweepLimit)
	if err != nil {
		d.log().Warn("sticker: sweep query failed", "err", err)
		return
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			continue
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return
	}
	for _, id := range ids {
		if d.running.isRunning(id) {
			continue // 在跑任务不重投（process 内 tryAcquire 兜底同进程去重）
		}
		select {
		case d.jobs <- id:
		default:
		}
	}
}

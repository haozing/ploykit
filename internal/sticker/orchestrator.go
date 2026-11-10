package sticker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/pg"
)

// 生产适配器：把 Engine 的纯状态机钩子接到 DB（generations 三表）、storagex、
// 事件（generation_events + wsx）与 quota（Reserve→Settle/Release）。
// 断点续跑（§5.5）：重跑时先读既有宫格状态，state=done 的整张跳过、其槽位沿用
// 落库结果，dedupeKey 断点键由 provider 层维护，进程重启不重复计费。
//
// 租户上下文（2026-11-07 审计 P0-1）：服务通道分两个面——
//   - 跨租户合法面（claim/sweep）：worker 事先不知道任务的工作区，无法设
//     app.workspace_id GUC，收敛为迁移 1010 的 SECURITY DEFINER 函数
//     app.sticker_claim_generation / app.sticker_sweep_candidates；
//   - 已知工作区的一切读写（loadExisting/saveSheet/saveSlot/finalize/
//     心跳取消检查）：统一走 pg.TenantExec/WithTenant 租户通道（事务内
//     SET LOCAL app.workspace_id），非 superuser + 非 BYPASSRLS 角色下全链路可用。

// DefaultClaimLease 是认领租约的缺省时长。必须大于单次生图调用的最长阻塞
// （hiapi PollTimeout 600s）加余量——租约内 worker 以每次生图调用前的心跳续租，
// 阻塞在单次生图轮询里时无心跳，租约短于该间隙会被误判死忘而被他例抢跑。
const DefaultClaimLease = 15 * time.Minute

// claim 是 claimTask 的返回（认领成功后的任务上下文）。styleSource/styleText/
// brief 是 docs/10 v2 的风格与主题输入（认领后按租户通道回读 generations 行）；
// themeID 是 Phase 2 的绑定主题（迁移 1018：1010 SD 函数的返回形状增补一列）。
type claim struct {
	wsID          string
	templateID    string
	styleID       string
	styleSource   string
	styleText     string // 自定义风格原文（custom 时非空）
	brief         string // 内容主题（S1 规划输入，可空）
	reservationID string
	themeID       string // 绑定用户主题 id（空 = 经典路径，不回写）
}

// runTask 认领并执行一个生成任务（worker 唯一入口）。
func (d *Deps) runTask(ctx context.Context, taskID string) error {
	c, ok, err := d.claimTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("sticker: claim task %s: %w", taskID, err)
	}
	if !ok {
		return nil // 已被取消/终态/他例持有效租约：无事可做
	}
	return d.execute(ctx, taskID, c)
}

// claimTask 经 SECURITY DEFINER 原子认领任务（迁移 1010）：pending 恒可领；
// generating/cutting 仅租约过期/无主/本 worker 可领。非 BYPASSRLS 角色可用。
// 认领成功后按租户通道回读 style_source/style_brief（迁移 1013 的 v2 输入；
// 认领动作已保证本 worker 持有租约，回读与执行无竞态）。
func (d *Deps) claimTask(ctx context.Context, taskID string) (claim, bool, error) {
	var c claim
	err := d.Pool.QueryRow(ctx, `
		SELECT workspace_id::text, template_id, style_id, reservation_id, COALESCE(theme_id, '')
		FROM app.sticker_claim_generation($1, $2, $3)`,
		taskID, d.workerID(), d.claimLease()).
		Scan(&c.wsID, &c.templateID, &c.styleID, &c.reservationID, &c.themeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return claim{}, false, nil
	}
	if err != nil {
		return claim{}, false, err
	}
	if err := d.loadStyleInputs(ctx, taskID, &c); err != nil {
		return claim{}, false, err
	}
	return c, true, nil
}

// loadStyleInputs 回读 v2 风格/主题输入（迁移 1013 列；1013 之前的行按缺省
// 值处理：style_source 空视为 template）。
func (d *Deps) loadStyleInputs(ctx context.Context, taskID string, c *claim) error {
	id, err := serviceIdentity(c.wsID)
	if err != nil {
		return fmt.Errorf("sticker: task %s workspace id %q: %w", taskID, c.wsID, err)
	}
	var source, briefCol string
	err = pg.TenantScan(ctx, d.Pool, id, `
		SELECT COALESCE(style_source, ''), COALESCE(style_brief, '')
		FROM generations WHERE id = $1 AND workspace_id = $2`,
		[]any{taskID, c.wsID}, &source, &briefCol)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if source == "" {
		source = StyleSourceTemplate
	}
	c.styleSource = source
	c.styleText, c.brief = parseStyleInputs(briefCol)
	return nil
}

// claimLease 返回认领租约时长（零值取缺省）。
func (d *Deps) claimLease() time.Duration {
	if d.ClaimLease <= 0 {
		return DefaultClaimLease
	}
	return d.ClaimLease
}

// workerID 返回本进程 worker 身份（claim/心跳/清扫共用同一值，空串自洽：
// 认领写入 claimed_by=” 后心跳同键匹配）。
func (d *Deps) workerID() string { return d.WorkerID }

// serviceIdentity 把任务的 workspace 换成服务通道租户身份（RLS 只按
// workspace_id 过滤；UserID 与工作区同值，与 Cancel 同口径）。
func serviceIdentity(wsID string) (pg.Identity, error) {
	id, err := uuid.Parse(wsID)
	if err != nil {
		return pg.Identity{}, err
	}
	return pg.Identity{WorkspaceID: id, UserID: id}, nil
}

// execute 组装 Engine 钩子并跑完一个任务。v2 动态物品流水线（docs/10 v2 §3）
// 在引擎 Run 前接线：S0 风格壳 → S1 规划 → S2 风格样本 → S3 参考路由（引擎
// Run 内）→ D0 识图命名（NameSheet 钩子，切图后）。StyleGen/LLM 端口为 nil
// 时全链路退化为默认路径（静态清单 + 模板壳，零额外调用，行为与现状一致）。
func (d *Deps) execute(ctx context.Context, taskID string, c claim) error {
	doneTask := d.stageSpan(taskID, "task")
	defer func() { doneTask("style_source", c.styleSource) }()
	id, err := serviceIdentity(c.wsID)
	if err != nil {
		return fmt.Errorf("sticker: task %s workspace id %q: %w", taskID, c.wsID, err)
	}
	tpl, ok := d.template(c.templateID)
	if !ok {
		return fmt.Errorf("sticker: task %s references unknown template %s", taskID, c.templateID)
	}
	// 图纸模式（2026-11-11）：把 sheets 的相对参考图解析为绝对路径（相对模板
	// 自身目录、缺失回退模板根目录）——GenerateSheet 收解析后的 Refs，hiapi
	// i2i 双参考（白膜角度基准在前、验收彩图在后）。
	d.resolveSheetRefs(&tpl)
	// P1-6：ProjectDocBuilder 的第二输入是 projectDocBase 指向的
	// project.template.json（壳图 + 七点几何），不是 template.json
	// （pipeline/projectdoc.Build 的输入 schema 如此）。
	var tplJSON []byte
	if rawDoc, hasDocBase := d.Templates.ProjectDocRaw(c.templateID); hasDocBase {
		tplJSON = rawDoc
	} // 缺它引擎按 project_doc_build_failed 收尾，不让任务悬死

	// v2 阶段：S0 风格壳（含 S2 样本与 S3 参考路由；模板风格时为无操作）。
	doneS0 := d.stageSpan(taskID, "S0_style_shell")
	shell := d.runStyleStages(ctx, taskID, c, &tpl, &tplJSON)
	doneS0("outcome", map[bool]string{true: "styled", false: "template_fallback"}[shell.styled], "bg_url", shell.url)
	// S1 规划：brief 非空 + LLM 通道 → 30 件计划（落库 planned_items）；失败
	// 回退静态清单。成功则以 planned desc_en 顶替图纸静态清单驱动生成。
	doneS1 := d.stageSpan(taskID, "S1_plan")
	plan := d.planSheetItems(ctx, id, taskID, c, tpl, c.brief, shell)
	doneS1("outcome", map[bool]string{true: "planned", false: "static_fallback"}[plan != nil])
	// D0 识图命名只在 v2 任务（风格或主题至少一项）启用——默认路径承诺
	// 「零额外调用」（docs/10 v2 §4），经典任务不产生任何 LLM/视觉调用。
	v2Task := c.styleSource != StyleSourceTemplate || c.brief != ""
	if plan != nil {
		for i, sp := range tpl.Sheets {
			if descs := planDescs(plan, sp.ID); descs != nil {
				tpl.Sheets[i].Items = descs
			}
		}
	}

	existing, err := d.loadExisting(ctx, id, taskID, tpl)
	if err != nil {
		return fmt.Errorf("sticker: load existing state for %s: %w", taskID, err)
	}

	in := RunInput{
		TaskID:       taskID,
		WorkspaceID:  c.wsID,
		StyleID:      c.styleID,
		ThemeID:      c.themeID,
		Template:     tpl,
		TemplateJSON: tplJSON,
		Slots: map[string]int{
			FaceLeft:  tpl.Faces[FaceLeft].Slots,
			FaceRight: tpl.Faces[FaceRight].Slots,
			FaceFloor: tpl.Faces[FaceFloor].Slots,
		},
		Styled:   shell.styled,
		Existing: existing,
	}
	eng := &Engine{
		Gen:          d.Gen,
		Cutter:       d.Cutter,
		Docs:         d.Docs,
		RetryBackoff: d.RetryBackoff,
		URLFor:       d.publicURL,
		Hooks: EngineHooks{
			// 心跳 + 取消检查合一：租约内续租（claimed_at=now），status 翻终态
			// 或租约被他例接手 → 0 行 → 视为取消（本例放弃，防双跑双计费）。
			Canceled: func() bool { return d.claimLost(ctx, id, taskID) },
			Emit: func(ev Event) {
				d.recordEvent(ctx, c.wsID, taskID, ev.Type, ev.Fields)
			},
			Sheet: func(s SheetSnapshot) {
				d.saveSheet(ctx, id, taskID, s)
			},
			Slot: func(sr SlotResult) (string, string, error) {
				return d.saveSlot(ctx, id, taskID, sr)
			},
			Finalize: func(out RunOutcome) error {
				return d.finalizeTask(ctx, id, taskID, c.reservationID, out)
			},
			// D0 识图命名（docs/10 v2 §8）：切图完整成功后 1 次视觉调用/宫格；
			// 命名落库 label/planned_desc/label_source 并返回槽位名供 manifest。
			// 默认路径任务（v2Task=false）与旧三面模式（无图纸语境）不适用
			// D0，返回 nil（label 走现状逻辑）。
			NameSheet: func(face string, sheetNo, expected int, pngPath string) map[int]SlotNaming {
				if !v2Task {
					return nil
				}
				var sp SheetSpec
				found := false
				for _, s := range tpl.Sheets {
					if s.ID == face {
						sp = s
						found = true
						break
					}
				}
				if !found {
					return nil
				}
				return d.nameSheetStickers(ctx, id, c.wsID, taskID, face, sp, expected, pngPath, plan)
			},
		},
	}
	if d.Log != nil {
		eng.Log = Slog(d.Log)
	}
	out, err := eng.Run(ctx, in)
	// Phase 2 主题回写（契约 model.go「管线回写」）：eng.Run 内 BuildProjectDoc
	// 成功（out.ProjectDoc 非空）且任务绑定主题时直写 themes 行。best-effort——
	// 失败只告警 + 失败事件，不改任务终态/返回值（引擎终态已落库）。
	d.writeBackThemeDoc(ctx, c.wsID, taskID, in.ThemeID, out)
	return err
}

// writeBackThemeDoc 是 Phase 2 的管线回写（2026-11-10，契约 model.go
// 「管线回写」段）：BuildProjectDoc 成功（out.ProjectDoc != nil——引擎只在
// OK>0 且组装成功时产出）且 RunInput.ThemeID 非空时，把编辑器文档经
// ThemeDocSink 直写 themes 行（source=user 的 review 行闭环到「可晋升」）。
// best-effort 语义：sink 为 nil（测试壳/未装配）或无绑定主题时跳过；写失败
// log.Warn + theme_doc_written 失败事件，不影响任务终态；成功发
// theme_doc_written 事件（payload 含 themeId）。
func (d *Deps) writeBackThemeDoc(ctx context.Context, wsID, taskID, themeID string, out RunOutcome) {
	if themeID == "" || out.ProjectDoc == nil {
		return
	}
	// 终态门（e2e T5/T3：capped/failed 任务可能产出残缺文档——回写会让审核面
	// 亮「Scene ready」误导晋升，且并发任务 last-write-wins 会用残稿覆盖完稿）。
	// 只回写 done/partial；capped/failed 记 WARN 供排障。
	if out.Status != StatusDone && out.Status != StatusPartial {
		d.log().Warn("sticker: theme doc write-back skipped (non-usable terminal state)",
			"task_id", taskID, "theme_id", themeID, "status", out.Status)
		d.recordEvent(ctx, wsID, taskID, EvThemeDocWritten, map[string]any{
			"themeId": themeID, "ok": false, "reason": "terminal state " + out.Status,
		})
		return
	}
	if d.ThemeDocSink == nil {
		return
	}
	if err := d.ThemeDocSink.SetProjectDoc(ctx, themeID, out.ProjectDoc); err != nil {
		d.log().Warn("sticker: theme project doc write-back failed",
			"task_id", taskID, "theme_id", themeID, "err", err)
		d.recordEvent(ctx, wsID, taskID, EvThemeDocWritten, map[string]any{
			"themeId": themeID, "ok": false, "reason": err.Error(),
		})
		return
	}
	d.recordEvent(ctx, wsID, taskID, EvThemeDocWritten, map[string]any{
		"themeId": themeID, "ok": true,
	})
}

// claimLost 心跳 + 取消检测（服务通道，租户 GUC 作用域内）：原子续租并回读
// 状态；0 行 = 已取消/终态/租约被接手 → 报告「已取消」让引擎立即放弃。
func (d *Deps) claimLost(ctx context.Context, id pg.Identity, taskID string) bool {
	var status string
	err := pg.TenantScan(ctx, d.Pool, id, `
		UPDATE generations SET claimed_at = now()
		WHERE id = $1 AND claimed_by = $2
		  AND status IN ($3, $4, $5)
		RETURNING status`,
		[]any{taskID, d.workerID(), StatusPending, StatusGenerating, StatusCutting},
		&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return true // 已取消 / 已终态 / 租约被接手
	}
	if err != nil {
		return false // 查询失败不误判取消
	}
	return false
}

// resolveSheetRefs 把模板 sheets 的相对参考图解析为绝对路径（2026-11-11 图纸
// 化契约：GenerateSheet 收解析后的 Refs）。解析根 = Deps.TemplatesDir（资产
// 磁盘真源 assets/templates/<id>/，theme/model.go id 键控约定）；解析结果与
// Sheets 同序对齐；上架时已校验存在，此处个别缺失仅告警跳过（少一张参考好
// 过任务中断）。Sheets 切片先与模板源缓存隔离（浅拷贝值数组即可：后续阶段
// 对 Refs/Items 的改写都是整字段赋值，不触碰共享底层数组——v2 S3 参考路由
// 依赖可变性）。
func (d *Deps) resolveSheetRefs(tpl *Template) {
	if d.TemplatesDir == "" || len(tpl.Sheets) == 0 {
		return
	}
	tpl.Sheets = append([]SheetSpec(nil), tpl.Sheets...)
	paths, ok := SheetRefPaths(*tpl, d.TemplatesDir, d.log())
	if !ok {
		return
	}
	for i := range tpl.Sheets {
		if i < len(paths) && len(paths[i]) > 0 {
			tpl.Sheets[i].Refs = paths[i]
		}
	}
}

// loadExisting 读回既有宫格/槽位状态：done 宫格的槽位灌入 Existing（续跑跳过）。
// 槽位区间按模板形状映射（sheetSlotSpan）：图纸模式 face=sheet.ID、槽位
// 1..Count；旧模式 sheet 1..4 按面内布局切分。
func (d *Deps) loadExisting(ctx context.Context, id pg.Identity, taskID string, tpl Template) (map[string]ExistingSlot, error) {
	var done map[string]bool
	err := pg.WithTenant(ctx, d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		done = map[string]bool{}
		rows, err := tx.Query(ctx, `
			SELECT face, sheet FROM generation_sheets
			WHERE task_id = $1 AND state = $2`, taskID, SheetDone)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var face string
			var sheet int
			if err := rows.Scan(&face, &sheet); err != nil {
				return err
			}
			start, end, ok := sheetSlotSpan(tpl, face, sheet)
			if !ok {
				continue
			}
			for idx := start; idx <= end; idx++ {
				done[slotKey(face, idx)] = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(done) == 0 {
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(done) == 0 {
		return nil, nil
	}

	existing := map[string]ExistingSlot{}
	err = pg.WithTenant(ctx, d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		srows, err := tx.Query(ctx, `
			SELECT face, idx, status, COALESCE(file,''), COALESCE(thumb,''), COALESCE(wpx,0), COALESCE(missing_reason,''),
			       COALESCE(label,''), COALESCE(planned_desc,''), COALESCE(label_source,'')
			FROM generation_stickers WHERE task_id = $1`, taskID)
		if err != nil {
			return err
		}
		defer srows.Close()
		for srows.Next() {
			var face, status, file, thumb, reason string
			var idx, wpx int
			var naming SlotNaming
			if err := srows.Scan(&face, &idx, &status, &file, &thumb, &wpx, &reason,
				&naming.Label, &naming.Planned, &naming.Source); err != nil {
				return err
			}
			k := slotKey(face, idx)
			if !done[k] {
				continue // 只信任 done 宫格的槽位（其余让引擎重算）
			}
			existing[k] = ExistingSlot{
				OK: status == StickerOK, File: file, Thumb: thumb, Wpx: wpx, Reason: reason,
				Naming: naming,
			}
		}
		return srows.Err()
	})
	if err != nil {
		return nil, err
	}
	return existing, nil
}

// saveSheet 落一次宫格状态迁移（租户通道）。
func (d *Deps) saveSheet(ctx context.Context, id pg.Identity, taskID string, s SheetSnapshot) {
	if _, err := pg.TenantExec(ctx, d.Pool, id, `
		UPDATE generation_sheets SET state = $4, attempt = $5
		WHERE task_id = $1 AND face = $2 AND sheet = $3`,
		taskID, s.Face, s.Sheet, s.State, s.Attempt); err != nil {
		d.log().Warn("sticker: persist sheet state", "task_id", taskID,
			"face", s.Face, "sheet", s.Sheet, "err", err)
	}
}

// saveSlot 落一个槽位终态：ok → 先 Put 贴纸/缩略图再更新行（先图后 manifest
// 的产物序，§5.8）；missing → 更新行记原因。返回对外 URL 供 manifest 使用
// （P1-1：贴纸走域内鉴权路由，缩略图留在 gen/ 前缀下由 ProtectUploads 把守）。
func (d *Deps) saveSlot(ctx context.Context, id pg.Identity, taskID string, sr SlotResult) (fileURL, thumbURL string, err error) {
	if !sr.OK {
		if _, err := pg.TenantExec(ctx, d.Pool, id, `
			UPDATE generation_stickers SET status = $4, missing_reason = $5, file = NULL, thumb = NULL, wpx = NULL
			WHERE task_id = $1 AND face = $2 AND idx = $3`,
			taskID, sr.Face, sr.Index, StickerMissing, sr.Reason); err != nil {
			return "", "", err
		}
		return "", "", nil
	}
	stickerKey := stickerKeyFor(taskID, sr.Face, sr.Index)
	thumbKey := thumbKeyFor(taskID, sr.Face, sr.Index)
	// TODO(integrate): 缩略图换 internal/pipeline/cutout.Thumb（256px CatmullRom）；
	// 占位阶段 thumb 与贴纸同图（编辑器侧只影响加载体积，不影响契约）。
	if _, err := d.Store.Put(ctx, stickerKey, "image/png", bytes.NewReader(sr.PNG)); err != nil {
		return "", "", err
	}
	if _, err := d.Store.Put(ctx, thumbKey, "image/png", bytes.NewReader(sr.PNG)); err != nil {
		return "", "", err
	}
	if _, err := pg.TenantExec(ctx, d.Pool, id, `
		UPDATE generation_stickers SET status = $4, file = $5, thumb = $6, wpx = $7, missing_reason = NULL
		WHERE task_id = $1 AND face = $2 AND idx = $3`,
		taskID, sr.Face, sr.Index, StickerOK, stickerKey, thumbKey, sr.Wpx); err != nil {
		return "", "", err
	}
	return d.publicURL(stickerKey), d.Store.URL(thumbKey), nil
}

// finalizeTask 终态落点：先图后 manifest（manifest.json 是完成标志），再落
// project_doc.json、更新 generations 行，最后 quota 结算（done/partial →
// Settle(1)；failed/canceled/capped → Release）。租户通道内执行；guarded
// UPDATE 三重护栏：状态未翻终态 + 租约仍在本 worker 手里（取消竞态/他例接手
// 时 0 行受影响，跳过终态与配额改写）。
func (d *Deps) finalizeTask(ctx context.Context, id pg.Identity, taskID, reservationID string, out RunOutcome) error {
	if out.Status == StatusCanceled {
		// 取消由 Cancel() 负责状态/事件/配额，这里只保证不再改写终态。
		return nil
	}
	if out.Manifest != nil {
		if _, err := d.Store.Put(ctx, manifestKey(taskID),
			"application/json", bytes.NewReader(out.Manifest)); err != nil {
			return fmt.Errorf("sticker: put manifest for %s: %w", taskID, err)
		}
	}
	if out.ProjectDoc != nil {
		if _, err := d.Store.Put(ctx, projectDocKey(taskID),
			"application/json", bytes.NewReader(out.ProjectDoc)); err != nil {
			return fmt.Errorf("sticker: put project_doc for %s: %w", taskID, err)
		}
	}
	tag, err := pg.TenantExec(ctx, d.Pool, id, `
		UPDATE generations SET status = $2, manifest = $3, project_doc = $4
		WHERE id = $1 AND status IN ($5, $6) AND (claimed_by = $7 OR claimed_by IS NULL)`,
		taskID, out.Status, out.Manifest, out.ProjectDoc, StatusGenerating, StatusCutting, d.workerID())
	if err != nil {
		return fmt.Errorf("sticker: finalize row for %s: %w", taskID, err)
	}
	if tag.RowsAffected() == 0 {
		return nil // 已被取消/清扫接管：终态与配额由接管方负责
	}
	if err := d.settleQuota(ctx, reservationID, taskID, out.Status); err != nil {
		d.log().Warn("sticker: quota settle/release failed (TTL will reclaim)",
			"task_id", taskID, "status", out.Status, "err", err)
	}
	return nil
}

// settleQuota 按终态结算配额（幂等键防重放）。
func (d *Deps) settleQuota(ctx context.Context, reservationID, taskID, status string) error {
	if d.Quota == nil || reservationID == "" {
		return nil
	}
	switch status {
	case StatusDone, StatusPartial:
		_, err := d.Quota.Settle(ctx, reservationID, 1, settleIDemKey+taskID)
		return err
	default: // failed / capped
		_, err := d.Quota.ReleaseReservation(ctx, reservationID, 1, releaseIDemKey+taskID)
		return err
	}
}

// Cancel 把任务翻到 canceled 并返还配额（阶段外的任务不动）。
// 由未来 DELETE /generations/{id} 或管理面调用；worker 在下一次调用边界感知后放弃。
func (d *Deps) Cancel(ctx context.Context, wsID, taskID string) (bool, error) {
	id, err := uuid.Parse(wsID)
	if err != nil {
		return false, err
	}
	var reservationID string
	err = pg.WithTenant(ctx, d.Pool, pg.Identity{WorkspaceID: id, UserID: id}, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE generations SET status = $3
			WHERE id = $1 AND workspace_id = $2 AND status IN ($4, $5, $6)
			RETURNING COALESCE(reservation_id, '')`,
			taskID, wsID, StatusCanceled, StatusPending, StatusGenerating, StatusCutting).
			Scan(&reservationID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	d.recordEvent(ctx, wsID, taskID, EvTaskCanceled, nil)
	if reservationID != "" {
		if _, rerr := d.Quota.ReleaseReservation(ctx, reservationID, 1, releaseIDemKey+taskID); rerr != nil {
			d.log().Warn("sticker: release reservation on cancel", "task_id", taskID, "err", rerr)
		}
	}
	return true, nil
}

// publicURL 把存储 key 映射为对外 URL（P1-1）：gen/ 产物收敛到域内鉴权路由
// ——贴纸/manifest/project_doc 走 /api/v1/generations/...（会话 + workspace
// 校验后流式返回），其余（thumbs 等内部产物）留在 storagex 反代路径、由
// ProtectUploads 对 gen/ 前缀把守。
func (d *Deps) publicURL(key string) string {
	if rest, ok := strings.CutPrefix(key, "gen/"); ok {
		taskID, sub, ok2 := strings.Cut(rest, "/")
		if ok2 && taskID != "" {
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
	if d.Store != nil {
		return d.Store.URL(key)
	}
	return "/" + key
}

// storage key 布局（§5.8）：gen/{taskId}/...
func stickerKeyFor(taskID, face string, idx int) string {
	return fmt.Sprintf("gen/%s/stickers/%s-%02d.png", taskID, face, idx)
}

func thumbKeyFor(taskID, face string, idx int) string {
	return fmt.Sprintf("gen/%s/thumbs/%s-%02d.png", taskID, face, idx)
}

// manifestKey/projectDocKey 是终态产物 key（manifest 永远最后写，§5.8）。
func manifestKey(taskID string) string   { return "gen/" + taskID + "/manifest.json" }
func projectDocKey(taskID string) string { return "gen/" + taskID + "/project_doc.json" }

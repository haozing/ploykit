package assetpipe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
)

// D 步：图生 3D。把一件的透明 PNG 变成 GLB 模型。
//
// **接口待定**：具体供应商（Tripo / Rodin / 混元3D…）尚未接入。这里只定义
// 契约与登记格式——供应商定了，只需实现 Model3DGenerator，其余流程不变。
//
// 范围：只处理 Needs3D() 的件（variant/extract 的立体件）。平面件不走这里。

// Model3DGenerator 是图生 3D 供应商的接口。
//
// 实现方约定：
//   - 输入是白底回贴的产品图式 PNG（透明件压到纯白底上，见 FlattenOnWhite）；
//   - 材质中性、无主题色、无花纹——风格全部留给 F1；
//   - 幂等：dst 已存在且非空时可直接返回；
//   - 返回的 GLB 应已「落地」（最低点 y=0）并居中，便于 E1 统一机位渲染。
type Model3DGenerator interface {
	// Generate 把 seed 图转成 GLB，写到 dst。单件失败返回 error（调用方决定重试/回退）。
	Generate(ctx context.Context, seed string, dst string) error
	// Name 是供应商名（登记进 manifest 用）。
	Name() string
}

// ErrNo3DGenerator 是未接入供应商时的哨兵错误。
var ErrNo3DGenerator = errors.New("assetpipe: 未接入图生 3D 供应商")

// JobState 是已提交任务（断点续跑）的恢复结果。
type JobState string

const (
	JobDone         JobState = "done"    // GLB 已下载到 dst
	JobFailed       JobState = "failed"  // 混元侧任务失败（不重试，重新提交需走 Generate）
	JobStillRunning JobState = "running" // 还在跑（下次再查）
)

// JobSubmitter 是支持「只提交、返回 JobId」的供应商可选实现（与 JobResumer
// 配对使用：StepD 先提交登记 pending，再等待；轮询超时后重跑可恢复）。
type JobSubmitter interface {
	SubmitJob(ctx context.Context, imageBase64 string) (string, error)
}

// JobResumer 是支持「查询已提交任务」的供应商可选实现。
// StepD 重跑时对 pending 清单里的 JobId 优先调 ResumeJob——任务可能已在
// 上次运行中完成，不该重复提交（按件计费）。
type JobResumer interface {
	ResumeJob(ctx context.Context, jobID string, dst string) (JobState, error)
}

// ModelRecord 是资产库里一个 3D 模型的登记信息（规划文档 §10.13 manifest 契约）。
type ModelRecord struct {
	ID       string `json:"id"`       // u1/<archetype>_<variant>_<size> 等
	Source   string `json:"source"`   // 来源主题/件
	Provider string `json:"provider"` // 图生 3D 供应商
	Model    string `json:"model"`    // GLB 路径
	Seed     string `json:"seed"`     // 生成用的种子图
	Yaw      int    `json:"yaw"`      // E1 渲染时的选定朝向（度）
	Layered  bool   `json:"layered"`  // 是否支持 S4 分层
	// Up 是该模型的竖直轴覆盖（""/"x"/"y"/"z"；空 = 用调用方缺省 y）。
	// 混元烘焙朝向逐批漂移（现行批次 Y-up，老批次 fossil 曾 Z-up），逐件目检后写这里。
	Up string `json:"up,omitempty"`
}

// FlattenOnWhite 把透明件压到纯白底上，返回不透明图。
//
// 图生 3D 的种子图用产品图式白底：透明底在部分供应商那里会被当成黑色。
func FlattenOnWhite(src *image.NRGBA) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, src.Rect.Dx(), src.Rect.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.NRGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, image.Point{}, draw.Over)
	return dst
}

// StepD 对一批件做图生 3D，登记到 <run>/d/models.json。
//
// gen 为 nil 时使用 no-op 生成器（调用即报 ErrNo3DGenerator）。
// 已登记且 GLB 存在的件跳过（断点续跑）。
//
// 错误语义分两级：
//   - **配置级**（gen==nil 即未接入供应商）→ 立即返回 ErrNo3DGenerator，不开始批；
//     否则「以为 3D 建好了」比失败更糟。
//   - **单件级**（某件超时/被拒）→ 不中断整批，失败件记入清单，全部跑完后汇总返回。
func (r *Run) StepD(ctx context.Context, gen Model3DGenerator, seeds []string, ids []string) ([]ModelRecord, error) {
	if gen == nil {
		return nil, ErrNo3DGenerator
	}
	if len(seeds) != len(ids) {
		return nil, fmt.Errorf("assetpipe: D 步 seeds(%d) 与 ids(%d) 数量不一致", len(seeds), len(ids))
	}
	dir, err := r.StepDir(StepD)
	if err != nil {
		return nil, err
	}
	recPath := filepath.Join(dir, "models.json")

	done := map[string]bool{}
	var records []ModelRecord
	if b, err := os.ReadFile(recPath); err == nil {
		if err := json.Unmarshal(b, &records); err == nil {
			for _, rec := range records {
				if existsNonEmpty(rec.Model) {
					done[rec.ID] = true
				}
			}
		}
	}

	// pending 清单：已提交但未完成的 {id → jobID}。混元侧任务在轮询超时后
	// 仍会继续跑，重跑时先查它们（已完成则直接下载），**不重复提交**（按件计费）。
	pendingPath := filepath.Join(dir, "pending.json")
	pending := map[string]string{}
	if b, err := os.ReadFile(pendingPath); err == nil {
		_ = json.Unmarshal(b, &pending)
	}
	resumer, canResume := gen.(JobResumer)

	// 单件失败**不中断整批**：批量场景下一件超时（混元侧可能仍在跑）不该让
	// 后面的件不开始。失败件记入 failed 清单，全部跑完后汇总返回。
	var failed []string
	for i, id := range ids {
		if done[id] {
			continue
		}
		dst := filepath.Join(dir, id+".glb")
		seed := seeds[i]

		// ① 上次已提交的件：优先恢复（混元侧可能已完成）。
		if jobID, isPending := pending[id]; isPending && canResume {
			state, err := resumer.(JobResumer).ResumeJob(ctx, jobID, dst)
			switch {
			case err == nil && state == JobDone:
				// 恢复成功：登记并从 pending 移除。
				records = append(records, ModelRecord{
					ID: id, Source: r.Dir, Provider: gen.Name(), Model: dst,
					Seed: filepath.Join(dir, "seed-"+id+".png"), Yaw: 0,
				})
				_ = writeJSON(recPath, records)
				delete(pending, id)
				writeJSON(pendingPath, pending)
				continue
			case ctx.Err() != nil:
				// 外层取消/超时：JobId 留在 pending，下次再查。
				failed = append(failed, fmt.Sprintf("%s（恢复中断，JobId %s 已保留）", id, jobID))
				continue
			default:
				// 混元侧真失败了：从 pending 移除，走重新提交（下方正常路径）。
				_ = err
				delete(pending, id)
			}
		}

		img, err := LoadImage(seed)
		if err != nil {
			failed = append(failed, id+"（种子图读取失败）")
			continue
		}
		flat := filepath.Join(dir, "seed-"+id+".png")
		if err := writePNG(flat, FlattenOnWhite(img)); err != nil {
			failed = append(failed, id+"（种子图落盘失败）")
			continue
		}

		// 提交 + 等待 + 下载。提交成功即登记 pending——轮询超时后重跑可恢复
		//（混元侧任务还在跑，不重复提交）。
		// 实现：直接用 JobSubmitter/JobResumer 编排；不支持这两个接口的供应商
		// 回退到整体 Generate（无断点粒度，但兼容）。
		if submitter, ok := gen.(JobSubmitter); ok && canResume {
			img2, err := LoadImage(flat)
			if err != nil {
				failed = append(failed, id+"（种子图读取失败）")
				continue
			}
			b64, err := EncodeSeedJPEG(img2)
			if err != nil {
				failed = append(failed, id+"（编码失败）")
				continue
			}
			jid, err := submitter.SubmitJob(ctx, b64)
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s（提交失败: %v）", id, err))
				continue
			}
			pending[id] = jid
			writeJSON(pendingPath, pending)
			state, err := resumer.ResumeJob(ctx, jid, dst)
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s（轮询未完成，JobId %s 已保留，重跑自动恢复: %v）", id, jid, err))
				continue
			}
			_ = state
		} else if err := gen.Generate(ctx, flat, dst); err != nil {
			failed = append(failed, fmt.Sprintf("%s（%v）", id, err))
			continue
		}
		records = append(records, ModelRecord{
			ID: id, Source: r.Dir, Provider: gen.Name(), Model: dst, Seed: flat, Yaw: 0,
		})
		delete(pending, id)
		writeJSON(pendingPath, pending)
		// 每件成功即落盘——中断后不重复已完成的件（图生 3D 是按件计费的）。
		if err := writeJSON(recPath, records); err != nil {
			return records, err
		}
	}
	if len(failed) > 0 {
		return records, fmt.Errorf("assetpipe: D 步 %d/%d 件失败: %s",
			len(failed), len(ids), strings.Join(failed, "; "))
	}
	return records, nil
}

// LoadModels 读 d/models.json 模型清单。
func LoadModels(path string) ([]ModelRecord, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var recs []ModelRecord
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("assetpipe: models.json 解析失败: %w", err)
	}
	return recs, nil
}

// writeJSON 以缩进 JSON 原子落盘（临时文件 + rename）。
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".write-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

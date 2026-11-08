package hiapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// EnsureTask 断点续跑提交（client.py:178-199 ensure_task 移植）：key 已在本地
// manifest 则**先 GET 复查该任务终态**（审计 P0-2②③修复）——failed → 从
// manifest 淘汰该条（立即落盘，坏 taskId 不再固化）并重新提交；
// running/succeeded 等存活态照旧复用既有 taskId（进程崩溃/中断后重跑安全，
// 不重复计费）；GET 失败（通道抖动/响应异常）保守复用旧 taskId，绝不在状态
// 未知时重复提交。manifest 未命中则提交并**立刻落盘**再返回。全局 pace 由
// Submit 内的限流器保证。
func (c *Client) EnsureTask(ctx context.Context, key string, kind Kind, prompt string,
	imageRefs []string, aspect, background, quality string) (string, error) {
	c.mu.Lock()
	e, ok := c.manifest[key]
	c.mu.Unlock()
	if ok && e.TaskID != "" {
		t, err := c.Get(ctx, e.TaskID)
		switch {
		case err != nil:
			// 查询失败 ≠ 任务失败：Wait 自带轮询容错，这里保守复用，
			// 避免把可能仍在跑的任务错杀造成重复计费。
			return e.TaskID, nil
		case t.Status == "failed":
			c.mu.Lock()
			delete(c.manifest, key)
			serr := saveManifest(c.cfg.ManifestPath, c.manifest)
			c.mu.Unlock()
			if serr != nil {
				return "", fmt.Errorf("hiapi: manifest 淘汰落盘失败: %w", serr)
			}
			// 落到下方重新提交。
		default:
			return e.TaskID, nil
		}
	}

	taskID, err := c.Submit(ctx, kind, prompt, imageRefs, aspect, background, quality)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.manifest[key] = ManifestEntry{TaskID: taskID, Kind: string(kind)}
	err = saveManifest(c.cfg.ManifestPath, c.manifest)
	c.mu.Unlock()
	if err != nil {
		return "", fmt.Errorf("hiapi: manifest 落盘失败: %w", err)
	}
	return taskID, nil
}

// loadManifest 读本地任务清单；文件不存在视为空清单。
func loadManifest(path string) (map[string]ManifestEntry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]ManifestEntry{}, nil
		}
		return nil, err
	}
	m := map[string]ManifestEntry{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// saveManifest 原子落盘（临时文件 + rename），json.dump indent=1 同款可读格式。
func saveManifest(path string, m map[string]ManifestEntry) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(b, '\n')); err != nil {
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

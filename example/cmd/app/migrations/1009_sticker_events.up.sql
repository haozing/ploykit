-- 生成任务进度事件表（docs/09-tool-site-dev-plan.md §5.2 / §5.6）。
-- id 即序号：worker 每次状态迁移先写本表（真相源），再经 wsx 广播
-- sticker.task.progress（加速器）；前端对账一律 GET /api/v1/generations/{id}。
CREATE TABLE IF NOT EXISTS generation_events (
  id         bigserial PRIMARY KEY,
  task_id    text NOT NULL REFERENCES generations(id) ON DELETE CASCADE,
  type       text NOT NULL,                 -- task_created|task_started|face_started|sticker_done|face_done|task_cutting|task_done|task_failed|task_canceled
  payload    jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_generation_events_task ON generation_events (task_id, id);

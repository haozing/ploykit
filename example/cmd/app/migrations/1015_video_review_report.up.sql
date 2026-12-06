-- Product migration 1015: persisted ADVISORY scene/render review reports
-- (delivery audit r3, T3-13). Component publication stays the only review-
-- gated state machine; these rows are evidence reports an author/agent asks
-- for and reads back. One row per generated review; `kind` says which subject
-- (a project's lowered IR or a finished render's encoded output).
CREATE TABLE video_review_report (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL,
  kind text NOT NULL CHECK (kind IN ('scene', 'render')),
  project_id uuid REFERENCES video_project (id) ON DELETE CASCADE,
  render_id uuid REFERENCES video_render (id) ON DELETE CASCADE,
  project_version integer NOT NULL DEFAULT 0,
  source_hash text NOT NULL DEFAULT '',
  status text NOT NULL,
  report jsonb NOT NULL,
  evidence_digest text NOT NULL DEFAULT '',
  created_by text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (
    (kind = 'scene' AND project_id IS NOT NULL AND render_id IS NULL) OR
    (kind = 'render' AND render_id IS NOT NULL AND project_id IS NOT NULL)
  )
);
CREATE INDEX idx_video_review_report_scene ON video_review_report (workspace_id, project_id, created_at DESC)
  WHERE kind = 'scene';
CREATE INDEX idx_video_review_report_render ON video_review_report (workspace_id, render_id, created_at DESC)
  WHERE kind = 'render';

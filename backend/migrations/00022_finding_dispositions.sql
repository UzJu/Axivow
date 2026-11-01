-- +goose Up
CREATE TABLE finding_dispositions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
 assessment_run_id uuid NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
 finding_id uuid NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
 previous_state text NOT NULL,
 state text NOT NULL,
 actor_id text NOT NULL DEFAULT '',
 actor_name text NOT NULL DEFAULT '',
 assignee_id uuid,
 comment text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX finding_dispositions_task_idx ON finding_dispositions(organization_id,assessment_run_id,created_at DESC);
CREATE INDEX findings_assessment_idx ON findings(organization_id,assessment_run_id);
-- +goose Down
DROP INDEX findings_assessment_idx;
DROP TABLE finding_dispositions;

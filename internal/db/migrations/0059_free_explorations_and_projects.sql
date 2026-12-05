-- Exploration projects and free explorations (#309, ADR 0019).
-- Free explorations are not anchored to a course lesson or a paper; each
-- belongs to one of the user's exploration projects (by default the user's
-- built-in immutable 「默认」 project).
CREATE TABLE exploration_projects (
    id         bigserial   PRIMARY KEY,
    user_id    bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       text        NOT NULL CHECK (btrim(name) <> ''),
    is_default boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX exploration_projects_one_default
    ON exploration_projects (user_id) WHERE is_default;
CREATE UNIQUE INDEX exploration_projects_user_name
    ON exploration_projects (user_id, name);
CREATE INDEX exploration_projects_user
    ON exploration_projects (user_id, is_default DESC, id ASC);

ALTER TABLE explorations DROP CONSTRAINT explorations_on_one;
ALTER TABLE explorations ADD COLUMN project_id bigint REFERENCES exploration_projects (id);
ALTER TABLE explorations ADD COLUMN active_at timestamptz NOT NULL DEFAULT now();

UPDATE explorations e
SET active_at = GREATEST(
    e.created_at,
    COALESCE((
        SELECT MAX(t.created_at)
        FROM exploration_turns t
        JOIN exploration_nodes n ON n.id = t.node_id
        WHERE n.exploration_id = e.id
    ), e.created_at)
);

-- Every exploration belongs to exactly one source: a course lesson, a paper,
-- or an exploration project (free exploration).
ALTER TABLE explorations ADD CONSTRAINT explorations_on_one CHECK (
    (course_id IS NOT NULL)::int + (paper_id IS NOT NULL)::int + (project_id IS NOT NULL)::int = 1
);

CREATE INDEX explorations_project ON explorations (user_id, project_id) WHERE project_id IS NOT NULL;
CREATE INDEX explorations_recent ON explorations (user_id, active_at DESC, id DESC);

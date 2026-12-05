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
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT exploration_projects_default_name CHECK (NOT is_default OR name = '默认')
);

CREATE UNIQUE INDEX exploration_projects_one_default
    ON exploration_projects (user_id) WHERE is_default;
CREATE UNIQUE INDEX exploration_projects_user_name
    ON exploration_projects (user_id, name);
CREATE INDEX exploration_projects_user
    ON exploration_projects (user_id, is_default DESC, id ASC);

-- Protect each user's built-in 「默认」 project from being renamed, demoted, or
-- deleted directly while still permitting ON DELETE CASCADE when the user goes.
CREATE FUNCTION protect_default_exploration_project() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.is_default AND (
            NEW.is_default IS DISTINCT FROM true OR
            NEW.name IS DISTINCT FROM '默认' OR
            NEW.user_id IS DISTINCT FROM OLD.user_id
        ) THEN
            RAISE EXCEPTION 'default exploration project cannot be modified';
        END IF;
        RETURN NEW;
    ELSIF TG_OP = 'DELETE' THEN
        IF OLD.is_default AND EXISTS (SELECT 1 FROM users WHERE id = OLD.user_id) THEN
            RAISE EXCEPTION 'default exploration project cannot be deleted';
        END IF;
        RETURN OLD;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER exploration_projects_protect_default
    BEFORE UPDATE OR DELETE ON exploration_projects
    FOR EACH ROW EXECUTE FUNCTION protect_default_exploration_project();

-- Backfill the built-in 「默认」 project for all existing users.
INSERT INTO exploration_projects (user_id, name, is_default)
SELECT id, '默认', true FROM users
ON CONFLICT (user_id) WHERE is_default DO NOTHING;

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

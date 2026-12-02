-- SQLite. Postgres: postgres/20261122200400_member_project_grants.sql.
--
-- A project permission given to one member for one project (issue #73). When an ordinary member
-- creates a project, they get `projects.manage` here; an owner or admin can revoke it on the Roles
-- page. A membership that ends takes its rows along, as in project_members. The table starts empty.
CREATE TABLE member_project_grants (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    permission TEXT NOT NULL,
    PRIMARY KEY (project_id, user_id, permission),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships(workspace_id, user_id) ON DELETE CASCADE
);

CREATE INDEX member_project_grants_user ON member_project_grants (workspace_id, user_id);

.bail on
-- Rollback of migration 20261231175108_code_workspaces on sqlite, for an older binary (it refuses a newer schema).
-- Delete the project VMs first (Admin → Code workspaces, or ssh exe.dev rm <vm>): their rows go here.
-- Lost: code workspace settings, project VM rows, code tasks, VM usage.
BEGIN;
DROP TABLE code_vm_usage;
DROP TABLE code_tasks;
DROP TABLE code_projects;
DROP TABLE code_vm_settings;
DELETE FROM schema_migrations WHERE version = 20261231175108;
COMMIT;

# Audit Closure 2026-07-23

Context: root workspace audit closure pass, output recorded in `D:\Project\Go_project\AUDIT_CLOSURE_2026-07-23.md`.

Current state:
- `go test ./...` passes.
- Contract-checker route-missing P0 leads are false positives: `/api/v2/engines`, `/query`, `/icp/query`, and `/pdtools/*` are registered in `web/api/v2/handlers.go`.
- `/api/v2` route authorization is now scope-aware instead of presence-only.
- Read routes require `api:read`; query/ICP/PDTools execution routes require `api:execute`; credential write routes require `api:write`.
- `admin` permission still grants all route scopes through `APIKeyManager.CheckPermission`.
- Regression tests in `web/api/v2/handlers_auth_test.go` cover read access, read-only denial for execute routes, and execute-only denial for write routes.
- Existing memory note that all old 30 security findings were fixed remains historical; current closure status is API auth granularity, not missing auth middleware.

Validation:
- `go test ./web/api/v2` passed.
- `go test ./...` passed.

Compatibility impact:
- Existing API keys with empty permission lists must be migrated before using `/api/v2`.
- Read-only keys can no longer execute query, ICP, or ProjectDiscovery workflows.
- Execute-only keys can no longer write engine credentials.

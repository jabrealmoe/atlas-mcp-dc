# atlas-mcp-dc

Go MCP servers for Atlassian **Data Center**. Read `docs/STATUS.md` first. The full specification is `docs/BUILD_PROMPT.md`.

## Commands

- Test: `go test -race ./...`
- Lint: `gofmt -l .`, `go vet ./...` and `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`
- Update generated docs: `go run ./tools/docgen`
- Check the catalog: `go run ./tools/specsync fetch`, then `go run ./tools/specsync check-catalog`

## Rules

- Every tool call goes through `internal/pipeline`. Only `internal/atlassian` sends requests to Atlassian.
- Never invent an endpoint, field or permission. Check the pinned specs. Don't use Cloud APIs.
- Every operation in `internal/catalog/operations.json` needs a status. Tool metadata in `tools.json` needs evidence. Use the stricter access level when unsure.
- `Prepare` must not change anything. It finds the item's real ID and location, and writes use that ID.
- Mark a request as `Read` only if it has no side effects. Writes are never retried.
- Never add a tool that accepts a URL, HTTP method, path, header or credential.
- Don't use `live-verified` unless the tool was tested on a real instance, with the version and date recorded.
- Report sizes in bytes. Don't call them tokens.
- The repository is public. Never commit specs, secrets, real hostnames or instance data.
- Use feature branches and pull requests. Don't push to `main` or merge unless the owner asks you to.

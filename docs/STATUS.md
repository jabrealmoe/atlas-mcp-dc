# Project status

Updated: **2026-12-01**

| Phase | Status |
|---|---|
| 0. Research | In review |
| 1. Working slice | **In review. Don't start Phase 2 until the owner approves it.** |
| 2–7 | Not started |

## Phase 1

- **13 tools**, covering all five API areas, all four access levels, and read, write and destructive actions. See the [tools](TOOLS.md), [coverage](COVERAGE.md) and [permissions](PERMISSIONS.md).
- All 743 operations have a status: 13 implemented, 718 deferred and 12 excluded. Deferred operations **haven't been reviewed yet**.
- **Live testing:** none. All 13 tools are `mock-tested`, and no permission or authentication method has been tested on a live instance.

## Known gaps

**To test on a live instance**
- PAT access, WebSudo, permission checks and proxy behavior.
- **Response formats:** the specs show a single item for board lists and cluster nodes, but they're described as lists. The Confluence spec doesn't list `userKey` or `username` for the current user. If a response is missing what the code needs, the call fails, or the server doesn't start.
- Whether Confluence keeps a page's parent and other details after a text edit.
- Confluence 11.x. The tools allow it, but they've only been tested with mock data.

**Not built yet**
- Product version checks, detection of read-only instances (`INSTANCE_READ_ONLY`) and `atlasctl doctor`.
- A check for credentials shared between processes. Operators must keep accounts separate.
- HTTP, OAuth, search and full-list modes, app packs, OpenTelemetry, containers and releases.
- Token measurements. Tool definition sizes are in bytes, and no savings have been proven.
- Tests with AI models. Any paid tests need the owner's approval.
- A server code generator. The catalog and tools are written by hand, and only the docs are generated. Choose an approach before adding tools in bulk in Phase 2.

Go reports statement coverage, **not branch coverage**. The 90% branch coverage goal for safety code hasn't been measured.

## Waiting for answers

Until these are answered, we use the safe defaults in the [build prompt](BUILD_PROMPT.md#16-start-now).

- [ ] Which Jira, JSM and Confluence versions do you run, and do they use context paths?
- [ ] Which apps and versions should have packs first?
- [ ] Will you use PATs or OAuth, and is WebSudo on?
- [ ] Do you need only stdio, or shared HTTP too? If HTTP, which identity provider and gateway do you use?
- [ ] Can you provide disposable, licensed test instances?
- [ ] Which licence should this repository use?
- [ ] Who can review Atlassian's terms before release?

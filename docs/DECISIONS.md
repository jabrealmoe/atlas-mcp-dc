# Decisions

Record important decisions here. Don't delete old ones; mark them as replaced and link to the new decision.

| ID | Decision | Reason and effect |
|---|---|---|
| D001 | Use Go for all three servers. | One program is easy to install on self-hosted networks, and one language means one copy of the security code. Custom fields need extra care. |
| D002 | Use the MCP SDK's low-level `Server.AddTool`. | Every call can use the same pipeline. We must validate inputs and outputs ourselves. |
| D003 | Store our catalog as JSON and embed it in the programs. | JSON needs no extra parser. The loader rejects unknown fields, and unclassified operations fail the build. |
| D004 | Identify operations by product, method and normalized path. | This removes shared Jira operations from JSM without mixing up Jira and Confluence. Operation IDs are only supporting information. |
| D005 | Don't commit Atlassian's specs or text. | Redistribution rights are unclear. Full checks need a download, while normal tests work offline. |
| D006 | Use PATs and stdio in Phase 1. | Each process has one local identity. HTTP and OAuth need separate protections in Phase 5. |
| D007 | Bind approvals to the exact action using HMAC. Keep one-time-use records in memory for Phase 1. | A restart cancels pending approvals. **Before any HTTP release, Phase 5 must add a shared store that fails safely.** |
| D008 | Don't allow critical actions in Phase 1. | They need an approval method the operator controls outside the MCP client, which hasn't been built. The server refuses to load critical tools. |
| D009 | Only allow destructive calls to loopback test servers in Phase 1. | Phase 1 requires mock-only destructive testing. The server enforces this rule, so it doesn't rely on documentation alone. |
| D010 | Set size limits in bytes. | Byte counts are repeatable and work for any model. They aren't token counts. |
| D011 | Return both structured JSON and compact JSON text. | The MCP spec recommends text for compatibility. This may duplicate data in some clients, so we measure each part separately. |
| D012 | Treat access levels as tool limits, not Atlassian permissions. | Every call still needs permission from Atlassian. A stolen PAT isn't limited by the server's access level. |
| D013 | Save an audit record before every write. | If the record can't be saved, the write doesn't happen. Local files aren't tamper-proof. |
| D014 | Check the target's location before its permissions. | This keeps error messages from showing whether something outside the allowlist exists. Response times may still give clues. |
| D015 | The operator sets the product version. | Tool availability doesn't change while the server runs. The server doesn't check the version yet. |
| D016 | Classify the Assets object read as `delegated`. | The spec doesn't document object permissions, so we use the stricter level until it's tested on a live instance. |
| D017 | Require approval for every JSM comment, and refuse Jira comments on JSM issues. | A wrong visibility setting could show internal notes to customers. |
| D018 | Edit a page by replacing text that appears exactly once. | This protects the rest of the page after a partial read, and keeps requests small. |
| D019 | Ignore proxy settings. | A proxy could receive the token. If a network requires one, support needs its own security review. |

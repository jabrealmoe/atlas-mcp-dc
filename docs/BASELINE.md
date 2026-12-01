# Research baseline

Checked on **2026-12-01**. Recheck this page before each release.

## Versions

| Item | Baseline | Evidence and limits |
|---|---|---|
| Jira Software | 11.3 LTS (11.3.14) | [Release notes](https://confluence.atlassian.com/jirasoftware/jira-software-release-notes-776821069.html). Only early-access builds of 12.0 were found. |
| JSM and Assets | 11.3 LTS (spec 11.3.14) | [LTS change log](https://confluence.atlassian.com/servicemanagement/jira-service-management-11-3-x-long-term-support-release-change-log-1689289003.html) |
| Confluence | 10.2 LTS (10.2.23) | [Release notes](https://confluence.atlassian.com/doc/confluence-10-2-release-notes-1652924013.html). Atlassian labels 11.0 "Latest" and links to 11.1 release notes. **We have not confirmed that 11.1 is generally available.** |
| MCP | 2026-07-28 | [Specification](https://modelcontextprotocol.io/specification/2026-07-28) |
| Go MCP SDK | v1.9.0 | Its README lists 2026-07-28 and 2025-11-25 support. Its 2025-11-25 entry has a footnote, so check the limits before claiming full support. |
| Go | Language 1.26, toolchain 1.27.4 | The [Go download feed](https://go.dev/dl/?mode=json) listed 1.27.4 and 1.26.11. |

Atlassian says these Data Center products become read-only on [March 28, 2029](https://www.atlassian.com/licensing/data-center-end-of-life).

## API operations

`go run ./tools/specsync fetch` downloads the documents listed in [`specs/sources.lock.json`](../specs/sources.lock.json). It accepts HTTPS from one host, refuses redirects, limits file sizes, and checks SHA-256 hashes before saving. `inventory` checks the hashes again and counts the operations.

| Domain | Unique operations |
|---|---:|
| Jira platform and auth | 391 |
| Jira Software Agile | 46 |
| JSM | 61 |
| Assets | 62 |
| Confluence 10.2 | 183 |
| **Total** | **743** |

The JSM document repeats the 391 Jira platform and auth operations. The tool removes them by comparing the HTTP method and path, ignoring path parameter names. Jira and Confluence are compared separately because both use paths under `/rest/api`.

### Confluence 10.2.23 and 11.1.0

Both documents contain the same 183 method and path pairs. A full comparison found:

| Change | Result |
|---|---|
| Operations added or removed | 0 |
| Operations changed | 1: `POST /rest/api/content/bulk/page/delete` |
| Schemas added or removed | 0 |
| Schemas changed | 5: `DetailedInvocation`, `Person`, `SiteRestoreSettings`, `Space`, `SpaceRestoreSettings` |

For example, the 11.1 restore settings no longer list `filename`. The 11.1 `Person` and `Space` schemas no longer list `_expandable` or `_links`. **Matching paths don't prove that versions are compatible.** Review the bulk delete and restore tools separately for each version. This comparison covers operation objects and component schemas, not actual server behavior.

## Authentication

| Method | What the documentation says | What we still need to test |
|---|---|---|
| Personal access token (PAT) | Sent as a bearer token and has the user's current permissions. The [PAT page](https://confluence.atlassian.com/enterprise/using-personal-access-tokens-1026032365.html) doesn't describe scopes. It was last modified on March 21, 2025, before the target versions. | Behavior on current versions, including admin endpoints and WebSudo |
| Jira user OAuth (3LO) | The [Jira 11.3 page](https://confluence.atlassian.com/adminjiraserver/jira-oauth-2-0-provider-api-1115659070.html) supports authorization code with PKCE. It lists `READ`, `WRITE`, `ADMIN` and `SYSTEM_ADMIN`, limited by the user's permissions. Refreshing replaces both tokens. | Agile, JSM, Assets, WebSudo and simultaneous refreshes; Confluence needs its own research |
| Service account (2LO) | The [service account page](https://confluence.atlassian.com/enterprise/how-service-accounts-work-in-data-center-1627556033.html) says admin, system admin and project admin endpoints are unavailable. It is inconsistent about Confluence project admin access, so we apply the stricter rule. Jira initially supported only `/rest/api/2/`. | Current support for each operation |
| Basic authentication | Off by default in new Jira 11 and Confluence 10 installations. | Not supported by this project |
| WebSudo | The Jira spec mentions it and includes an operation to end a session. **The WebSudo documentation page couldn't be read, and the PAT and Jira OAuth pages don't mention it.** | Everything. Treat support as unverified for every authentication method. |

A PAT has no documented scope limit, so **a server's access level can't reduce what a stolen PAT can do**. Use a separate Atlassian account with only the permissions needed for each deployment.

## Terms review

This is an engineering note, **not legal advice**.

- The [Developer Terms](https://developer.atlassian.com/platform/marketplace/atlassian-developer-terms/) (effective December 1, 2025) limit copying and distributing the "Atlassian Platform." A partly summarized copy of the page says this includes APIs, SDKs and tools. The terms don't specifically mention publishing OpenAPI documents.
- The section on permitted use describes **Marketplace Apps**. Whether and how it covers an independent, self-hosted integration **is unresolved**. Other sections restrict competing products, some kinds of testing, and implying that Atlassian endorses a project.
- We couldn't read the Atlassian Customer Agreement. Sections of the Developer Terms after 9.6 were available only as a summary. No AI-specific rule was found in the parts we reviewed, **but that doesn't prove there isn't one**.

Until someone qualified has reviewed the terms:

1. Never commit, package or publish Atlassian's specs, schemas or descriptions. They stay in the git-ignored `specs/cache/` folder.
2. Commit only URLs, hashes, counts, HTTP methods and paths, plus metadata, schemas and descriptions we write ourselves. Have the method and path inventory reviewed too.
3. Don't use Atlassian logos, and state clearly that the project is independent.
4. **Get a terms review before any release or Marketplace use.**

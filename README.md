<div align="center">

<img src="docs/assets/banner.svg" alt="atlas-mcp-dc: an AI client connects through a policy gate to the jira, jsm + assets and confluence servers" width="100%">

<br><br>

![Status: design phase](https://img.shields.io/badge/status-design_phase-f59e0b?style=for-the-badge)
![Target: 520 tools](https://img.shields.io/badge/target-520_tools-14b8a6?style=for-the-badge)
![Planned stack: TypeScript](https://img.shields.io/badge/planned_stack-TypeScript-3178c6?style=for-the-badge)
![MCP target: 2026-07-28](https://img.shields.io/badge/MCP_target-2026--07--28-7c3aed?style=for-the-badge)

**Three MCP servers that will connect AI assistants to self-hosted Jira, Jira Service Management and Confluence,<br>with access rules enforced by the server, not the prompt.**

[Coverage](#coverage) · [How it works](#how-it-works) · [Access levels](#access-levels) · [Roadmap](#roadmap) · [Build prompt](docs/BUILD_PROMPT.md)

</div>

---

> [!IMPORTANT]
> **This project is in the design phase, and there is nothing to install yet.** Everything below describes the planned design. The [build prompt](docs/BUILD_PROMPT.md) is the full specification.

## Why atlas-mcp-dc?

- 🏢 **Built for Data Center.** It uses Data Center APIs, with no Cloud endpoints mixed in.
- 🧰 **Broad coverage.** The target is 520 named tools based on Atlassian's official API specs, with a hard minimum of 300.
- 🔐 **Safe by default.** A new installation starts as a **read-only user**, and the AI can't raise its own access.
- 🧠 **Easy on context.** Load a small toolset, search for tools as needed, or show every permitted tool.
- 🧩 **Ready for apps.** Optional packs will add documented APIs from Data Center apps (plugins).

## Coverage

Atlassian's specs list **743 unique operations** after removing the Jira operations repeated in the JSM spec. Every operation will be included or have a documented reason for being left out.

| Server | API | Available operations | Tool target |
|:--|:--|--:|--:|
| 🔷 `jira` | Jira platform (REST v2 and auth) | 391 | **260** |
| 🔷 `jira` | Jira Software Agile | 46 | **40** |
| 🎧 `jsm` | Jira Service Management | 61 | **50** |
| 📦 `jsm` | Assets | 62 | **45** |
| 📘 `confluence` | Confluence REST | 183 | **125** |
| | **Total** | **743** | **520** |

Duplicates, unfinished tools and app-pack tools don't count toward the target.

**Main product targets:** Jira and JSM 11.3 LTS, and Confluence 10.2 LTS. Confluence 11.x is a secondary target. Versions will be checked again before the build starts.

## How it works

Every tool call will follow the same path, whether the AI calls a tool directly or finds it through search.

```mermaid
flowchart LR
    AI["AI client"] -->|MCP| S["jira, jsm or confluence server"]
    S --> P{"Policy checks"}
    P -->|Denied| X["Safe error"]
    P -->|Allowed| A{"Approval needed?"}
    A -->|No| H["Atlassian HTTP client"]
    A -->|Yes| U["Human decision"]
    U -->|Approved| H
    U -->|Declined or unavailable| X
    H <-->|REST| DC["Your Data Center instance"]
    H --> R["Limit and redact output"]
    R -->|Result| AI
    X --> AI
    P -.-> L[("Audit log")]
    U -.-> L
    H -.-> L
```

### Choose how tools appear

Operators will choose one mode when the server starts:

| Mode | What the AI sees | Best for |
|:--|:--|:--|
| `toolsets` *(default)* | A small core set, or the toolsets you choose | Everyday work |
| `search` | A few core tools, plus tool search | Broad access with less context |
| `full` | Every tool allowed by policy | Clients with their own tool search |

All three modes will follow the same access rules.

## Access levels

| Level | Designed for |
|:--|:--|
| 👤 **User** *(default)* | Everyday work with issues, requests, pages and search |
| 🗂️ **Delegated admin** | Managing specific projects, spaces, service desks or Assets schemas |
| ⚙️ **Admin** | Product-wide settings, such as schemes, fields and groups |
| 🛡️ **System admin** | System operations, such as clustering, upgrades and site backups |

These levels limit which tools are available. They **don't grant Atlassian permissions**, so each call will still need the right permission in Jira, JSM, Assets or Confluence. Each tool's level will be confirmed during development.

### Built-in guardrails

- **Writes are off by default.** Destructive actions need a separate setting and human approval.
- **Admin access is separate.** Each enabled access level uses its own process or endpoint and credentials. Admin and system admin access must also be turned on explicitly.
- **The AI can't approve its own actions.** If trusted human approval isn't available, the action is denied.
- **Admin protections stay on.** The servers won't bypass WebSudo, Jira's extra admin sign-in check, or use service accounts for any of the three admin levels.
- **There's no "call any endpoint" tool.** Each tool uses fixed, reviewed API operations.
- **Atlassian content is untrusted.** Text in an issue or page can't change access rules or approve an action.

## App packs

App packs will be optional and **off by default**. The plan includes at least three, chosen based on the apps in use and the quality of their documentation. **No apps are supported yet.**

Candidates include ScriptRunner (operator-defined endpoints only), Tempo, Xray, Zephyr and Structure. Each API must be checked against the vendor's documentation before it's added. See the [app pack requirements](docs/BUILD_PROMPT.md#8-app-plugin-packs).

## Roadmap

- [ ] **Phase 0: Research.** Check versions, specs, terms and security risks
- [ ] **Phase 1: Working slice.** Build about 12 tools across all three servers, then stop for review
- [ ] **Phase 2: Jira.** Reach at least 300 platform and Agile tools
- [ ] **Phase 3: JSM and Assets.** Add at least 95 tools
- [ ] **Phase 4: Confluence.** Add at least 125 tools and check 11.x compatibility
- [ ] **Phase 5: Scale and HTTP.** Add all tool modes and secure multi-user access
- [ ] **Phase 6: App packs.** Build the framework and at least three packs
- [ ] **Phase 7: Release readiness.** Complete testing, containers and guides

A tool will be marked `live-verified` only after it works on a real Data Center instance. Passing mock tests won't be enough.

## Start the build

The project is designed to be built with [Claude Code](https://code.claude.com/docs):

1. Read the [build prompt](docs/BUILD_PROMPT.md), especially the [Git rules](docs/BUILD_PROMPT.md#14-git-rules). They allow Claude to push feature branches and open pull requests, but not to push to `main` or merge.
2. Open a new Claude Code session in your local copy of this repository.
3. Paste in everything below the first horizontal line of the prompt.
4. Review the results when the build stops at the end of Phase 1.

> [!WARNING]
> This repository is public. Never commit credentials, licence keys, private hostnames or data from your Atlassian instance. Never run live tests against production.

## Data Center end of life

Atlassian says the Data Center products covered here will become **read-only on March 28, 2029**. The servers are designed to keep reads working after that and return a clear error for writes. See [Atlassian's announcement](https://www.atlassian.com/licensing/data-center-end-of-life).

## Project information

- **Licence:** not chosen yet.
- **Affiliation:** this is an independent project. It is not affiliated with or endorsed by Atlassian. Atlassian, Jira and Confluence are trademarks of Atlassian. Other product names belong to their respective owners.

<div align="center">
<br>

**Your Data Center. Your AI. Your rules.**

</div>

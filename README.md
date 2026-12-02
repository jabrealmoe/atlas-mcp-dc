<div align="center">

<img src="docs/assets/banner.svg" alt="atlas-mcp-dc: an AI client connects through a policy gate to the jira, jsm + assets and confluence servers" width="100%">

<br><br>

![Status: mock-tested preview](https://img.shields.io/badge/status-mock--tested_preview-f59e0b?style=for-the-badge)
![Target: 520 tools](https://img.shields.io/badge/target-520_tools-14b8a6?style=for-the-badge)
![Built with Go](https://img.shields.io/badge/built_with-Go-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![MCP target: 2026-07-28](https://img.shields.io/badge/MCP_target-2026--07--28-7c3aed?style=for-the-badge)

**Three MCP servers that will connect AI assistants to self-hosted Jira, Jira Service Management and Confluence,<br>with access rules enforced by the server, not the prompt.**

[Why Data Center](#still-on-data-center-you-still-deserve-good-ai-tools) · [Compare](#how-it-compares) · [Coverage](#coverage) · [Token savings](#saving-tokens) · [How it works](#how-it-works) · [Access levels](#access-levels) · [Roadmap](#roadmap) · [Build prompt](docs/BUILD_PROMPT.md)

</div>

---

> [!IMPORTANT]
> **This is an early preview with 13 tools, and they've only been tested with mocks.** None has been tested on a real Atlassian instance, so don't use this with production data. The other tools, HTTP, OAuth, search mode, app packs and downloads are **still planned**. See the [current status](docs/STATUS.md).

## Try the preview

You need Go 1.26 or later. Go may automatically download the version this project uses.

```bash
go build -o bin/ ./cmd/...
```

This creates `atlas-jira`, `atlas-jsm`, `atlas-confluence` and the `atlasctl` settings checker in `bin/`. To connect one to your AI client, follow the [configuration guide](docs/CONFIGURATION.md). Use a **test instance** and an account with only the permissions it needs.

| Working in the preview (mock-tested) | Still planned |
|:--|:--|
| [13 tools](docs/TOOLS.md) across Jira, Agile, JSM, Assets and Confluence | The rest of the 520-tool target |
| Four access levels, allowlists and read-only mode | Live testing for every tool |
| One-time human approvals and audit records | Critical actions, and destructive actions outside local tests |
| Local connections (stdio) with personal access tokens | Secure HTTP for multiple users, and OAuth |
| Small toolsets, selected fields and size limits | Search and full-list modes, with measured token use |

## Why atlas-mcp-dc?

- 🏢 **Built for Data Center.** It uses Data Center APIs, with no Cloud endpoints mixed in.
- 🧰 **Broad coverage.** The target is 520 named tools based on Atlassian's official API specs, with a hard minimum of 300.
- 🔐 **Safe by default.** A new installation starts as a **read-only user**, and the AI can't raise its own access.
- 🧠 **Easy on context.** Load a small toolset, search for tools as needed, or show every permitted tool.
- 🧩 **Ready for apps.** Optional packs will add documented APIs from Data Center apps (plugins).
- 🥣 **Low in slop.** No made-up endpoints, unproven token savings or tools added just to reach 520.

## Still on Data Center? You still deserve good AI tools

Some teams can't just "move to Cloud." They may have rules about where data is stored, classified work, government approvals, isolated networks, custom apps, or a migration that will take years. They still have work to do in the meantime.

### What Atlassian has said

| Date | What happens |
|:--|:--|
| **March 30, 2026** | Sales to new customers ended |
| **Until March 28, 2029** | Atlassian provides technical support, fixes for **critical** security issues, and connectors from Data Center to its Cloud |
| **March 30, 2028** | Last day for existing customers to buy new licences, apps or expansions |
| **March 28, 2029** | Jira, JSM and Confluence Data Center become read-only |
| **After March 28, 2029** | Extended maintenance will be available to some customers **by exception only** |

<sub>Sources: Atlassian's [end-of-life page](https://www.atlassian.com/licensing/data-center-end-of-life) and [announcement](https://www.atlassian.com/blog/announcements/atlassian-ascend), checked on December 1, 2026. Neither page describes an MCP server that runs on Data Center, and neither promises new Data Center features. Atlassian also says it will support customers who need FedRAMP High or Impact Level 5 in their current environment until it has an authorized cloud option. Ask Atlassian what applies to you.</sub>

### Why this project is a better fit for the years ahead

It won't extend Atlassian's support or add features to its products. It's being designed to help teams get more from the Data Center systems they already have:

| What Data Center teams need | How this project plans to help |
|:--|:--|
| **Stability** | Focus on long-term support versions, check for API changes before adopting new ones, and avoid Cloud-only features |
| **Local control** | Run each server as a single program on your network, with no hosted service from this project |
| **Help for busy admins** | Cover schemes, permissions, system health and other admin work, as well as issues and pages |
| **Strong security** | Start as read-only, keep admin credentials separate, require human approval for risky actions, and save a record before every change |
| **Custom setups** | Add packs for documented app APIs, based on the apps teams use |
| **Migration planning** | Help teams review their projects, spaces, schemes and permissions. This isn't a migration tool. |
| **Life after March 2029** | Keep reads working on read-only systems, and return clear errors for writes. Teams with extended maintenance can test and continue using supported versions. |

**Existing servers may already meet your needs**, and some support Data Center today. This project aims to be the better choice for teams that need **broad admin coverage, strict controls and a plan for Data Center through 2029**. It still has to prove that.

> [!NOTE]
> **Running the server on your network doesn't mean your data stays there.** Your AI client sends tool results to the model it uses. If data must stay on your network, use an approved model hosted there. If your system is still running after support ends, follow Atlassian's guidance and your security team's advice. This project can't fix security problems in Atlassian's products.

## How it compares

**If you need something that works today, use one of the existing servers.** This project is only an early preview. It's meant for teams that run Data Center and need broad admin coverage with strict controls.

| | **atlas-mcp-dc** *(planned)* | [mcp-atlassian](https://github.com/sooperset/mcp-atlassian) | [atlassian-dc-mcp](https://github.com/b1ff/atlassian-dc-mcp) | [Atlassian's official server](https://github.com/atlassian/atlassian-mcp-server) |
|:--|:--|:--|:--|:--|
| **Available now** | 🧪 13-tool preview | ✅ Yes | ✅ Yes | ✅ Yes |
| **Data Center** | ✅ Only focus | ✅ Yes, plus Cloud | ✅ Yes | ❌ Cloud only |
| **Products** | Jira, JSM, Assets, Confluence | Jira, Confluence¹ | Jira, Confluence, Bitbucket¹ | Many Cloud products |
| **Tools** | 13 now, 520 target | 98 | Not compared | Not compared |
| **Choosing tools** | Toolsets now; search and full list planned | Toolset support² | Not compared | Finds tools on demand |
| **Language** | Go | Python | TypeScript | Hosted service |

<sub>Checked on December 1, 2026, using each project's README and repository. We haven't tested or security-reviewed these servers. "Not compared" doesn't mean a feature is missing. ¹ Main products named in the README; other features may be available. ² Based on the repository's source files.</sub>

More tools don't automatically make a server better. The goals that set this project apart are **reviewed permissions for every tool, four server-enforced access levels, separate admin credentials, human approval for risky actions, and a documented status for every official API operation**.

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

**Built so far:** 13 tools. See the [coverage report](docs/COVERAGE.md). Duplicates, unfinished tools and app-pack tools don't count toward the target.

**Main product targets:** Jira and JSM 11.3 LTS, and Confluence 10.2 LTS. Confluence 11.x is a secondary target. Versions will be checked again before each release.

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

Operators will choose one mode when the server starts. **Only `toolsets` is available now.**

| Mode | What the AI sees | Best for |
|:--|:--|:--|
| `toolsets` *(default)* | A small core set, or the toolsets you choose | Everyday work |
| `search` | A few core tools, plus tool search | Broad access with less context |
| `full` | Every tool allowed by policy | Clients with their own tool search |

All three modes will follow the same access rules.

## Saving tokens

**Every token should earn its place.** Nobody needs 40 avatar links to find out that a ticket is still "In Progress."

Tool definitions and API responses both use up an AI model's context. These features are planned to keep them small:

| Strategy | How it saves tokens |
|:--|:--|
| **Load fewer tools** | Start with a small toolset, or search for tools when needed |
| **Return only useful fields** | Leave out avatars, links and empty schema details unless requested |
| **Set size limits** | Limit each response, and say clearly when something was left out |
| **Get one page at a time** | Return a cursor instead of every result |
| **Combine common steps** | Use one summary tool instead of passing several large responses through the model |
| **Keep the tool list stable** | Return tools in the same order, so AI clients that support prompt caching can reuse them |

Savings will depend on the AI client and the task. Search can also add extra steps, so it won't always use fewer tokens. We'll measure complete tasks, not just the size of the tool list, and publish the results before claiming any savings. Smaller responses must never hide missing results, errors or safety information.

<div align="center">

<img src="docs/assets/ai-slop.svg" alt="A cartoon bowl of green AI slop with googly eyes and a six-fingered hand. Its nutrition label lists 100% filler, 0% evidence and a made-up API endpoint." width="760">

**Today's special: a bowl of AI slop. We recommend ordering something else.**

| 🥣 Slop | 🍽️ What we're serving |
|:--|:--|
| `GET /rest/api/99/vibes` | Operations checked against Atlassian's published specs |
| "Trust me, I'm an admin" | Permission checks on every call |
| "Looks good, deleting it now!" | Human approval for that exact action |
| 40 avatar links and a partridge in a pear tree | The fields you need |
| "Revolutionary 10x token savings!!!" | Measurements first, claims later |
| Six fingers | However many your designer intended |

</div>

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

- [ ] **Phase 0: Research** *(in review)*: Check versions, specs, terms and security risks
- [ ] **Phase 1: Working slice** *(in review)*: Build 13 tools across all three servers, then stop for review
- [ ] **Phase 2: Jira.** Reach at least 300 platform and Agile tools
- [ ] **Phase 3: JSM and Assets.** Add at least 95 tools
- [ ] **Phase 4: Confluence.** Add at least 125 tools and check 11.x compatibility
- [ ] **Phase 5: Scale and HTTP.** Add all tool modes and secure multi-user access
- [ ] **Phase 6: App packs.** Build the framework and at least three packs
- [ ] **Phase 7: Release readiness.** Complete testing, containers and guides

A tool will be marked `live-verified` only after it works on a real Data Center instance. Passing mock tests won't be enough.

## Continue the build

Phases 0 and 1 are ready for review. The project is designed to be built with [Claude Code](https://code.claude.com/docs). After that review:

1. Read the [build prompt](docs/BUILD_PROMPT.md), especially the [Git rules](docs/BUILD_PROMPT.md#14-git-rules). They allow Claude to push feature branches and open pull requests, but not to push to `main` or merge.
2. Open a new Claude Code session in your local copy of this repository.
3. Ask Claude to read `CLAUDE.md`, `docs/STATUS.md` and the build prompt, then start the next approved phase.
4. Review each pull request before merging it.

> [!WARNING]
> This repository is public. Never commit credentials, licence keys, private hostnames or data from your Atlassian instance. Never run live tests against production.

## Project information

- **Licence:** not chosen yet.
- **Affiliation:** this is an independent project. It is not affiliated with or endorsed by Atlassian. Atlassian, Jira and Confluence are trademarks of Atlassian. Other product names belong to their respective owners.

<div align="center">
<br>

**Your Data Center. Your AI. Your rules.**<br>
<sub>No slop was served during the making of this README. Except the bowl.</sub>

</div>

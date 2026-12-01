# Threat model

**Status:** updated for Phase 1. [Test coverage](#test-coverage) shows which protections are tested. Everything else is still a requirement. All tests use mocks, and there hasn't been an independent security review.

## What we protect

- Atlassian credentials, data, permissions and availability
- The link between a person, their approval and the action taken
- Audit records and operator settings

## Trust boundaries

1. **Model to MCP server:** every argument may be hostile, including search queries and cursors.
2. **MCP client to server:** the client can change requests and approval responses. A client that approves actions without showing them to a person defeats form approval.
3. **Server to Atlassian:** responses may contain prompt injection, unexpected data or too much data.
4. **Operator to server:** the operator controls settings, files, credentials and the program itself. A malicious operator is outside this model.
5. **Build to release:** dependencies, generators, specs and CI can change what the program does.

Phase 1 uses stdio, with one local user and one Atlassian identity per process. Anyone who can control that process or read its token is already trusted. HTTP isn't available until Phase 5.

## Threats

| ID | Threat | Required protection | Remaining risk |
|---|---|---|---|
| T01 | **Prompt injection:** Atlassian content tells the model to misuse a tool. | Content can't change policy, settings or approval. Results are labelled as untrusted. Writes are off by default. | A model may still make harmful calls that the operator has allowed. |
| T02 | **Privilege escalation:** an argument or direct call raises access. | Access is set at startup, and the same policy runs for listing and calling. Hidden and unknown tools return the same error. | A wrong catalog classification could allow too much. Each one needs evidence and review. |
| T03 | **Confused deputy:** a caller uses someone else's Atlassian access. | Phase 1 is single-user. Phase 5 must use separate credentials for each person and never pass MCP tokens to Atlassian. | Everyone who can use a local process shares its identity. |
| T04 | **Stolen token:** a credential is exposed or misused. | Tokens come from protected files or the environment, stay out of arguments, output and logs, and go only to the configured origin. | PATs have no documented scopes, so a stolen one keeps the account's full permissions. |
| T05 | **SSRF:** a request reaches an unintended server. | Operators set the base URL. The client uses fixed paths, doesn't follow redirects, and checks IP addresses when connecting. Proxies are off in Phase 1. | Private networks must be allowed because Data Center often runs on them. |
| T06 | **Path tricks:** an argument changes the API path. | Path values use strict patterns and are encoded once. Dots, slashes and control characters are rejected where unsafe. | A reverse proxy may decode paths differently, so it needs live testing. |
| T07 | **Query injection:** text changes JQL, CQL or AQL limits. | Access limits are applied safely to the whole query and checked again in the results. Otherwise, the call is denied. | Totals and timing can still reveal information. Totals are left out when access is limited. |
| T08 | **Fake or reused approval:** a person didn't approve this exact action. | Approvals are signed, expire, work once, and match the user, instance, tool, arguments and target. Changing anything cancels them. | A dishonest client can approve without asking. Critical actions need a separate approval method and are blocked in Phase 1. |
| T09 | **Target changes after approval.** | Check the target again before the request, and use version checks where Atlassian supports them. | Without a version check in Atlassian's API, a small gap remains between the check and the request. |
| T10 | **Cross-user data leak.** | Phase 1 is single-user. Phase 5 must separate all caches, limits, approvals and credentials by user. | Phase 5 must prove this before release. |
| T11 | **Duplicate write:** a retry repeats a change. | Writes are never retried automatically. An unclear result returns `OUTCOME_UNKNOWN`. | A person must check what happened. |
| T12 | **Denial of service:** inputs, pages or responses use too many resources. | Limits on time, size, nesting, pages, calls and concurrency. | Expensive searches can still slow down Atlassian, so operators should set server-side limits too. |
| T13 | **Data theft:** too much data reaches a model or log. | Return selected fields, limit sizes, restrict projects and spaces, and don't log content. | Any result the model can see may leave the organization through its AI provider. |
| T14 | **Audit gaps:** actions are missing or records are changed. | Writes require a saved attempt record. Records leave out request bodies and secrets. | Local administrators can change local files. Use protected external storage when needed. |
| T15 | **Bad app pack:** a plugin pack goes around the rules. | Packs aren't available in Phase 1. Later, reviewed packs must use the same pipeline and can't add hosts or headers. | Operators must review and trust each pack. |
| T16 | **Supply-chain attack:** a dependency, spec or build step is changed. | Pinned versions and hashes, minimal dependencies, CI permissions and vulnerability checks. Generated changes are reviewed. | A pinned version may already be unsafe. |
| T17 | **TLS or network attack.** | Normal certificate checks and optional custom certificate authorities. Plain HTTP works only for explicitly enabled loopback tests. | A compromised trusted certificate authority can still intercept traffic. |
| T18 | **WebSudo bypass.** | Never store or replay admin passwords, copy cookies or disable WebSudo. | Some admin tools may not work until a supported method is proven. |

## Test coverage

Unless noted, these tests are in [`internal/app/app_test.go`](../internal/app/app_test.go).

| Threat | Tests | Still missing |
|---|---|---|
| T01 | `TestDefaultsAreReadOnlyUser`, `TestResultsLeaveOutExtraDataAndKeepExactValues` | Tests with AI models and malicious content |
| T02 | `TestAccessMatrix`, `TestMCPClients`, [policy tests](../internal/policy/policy_test.go), [catalog tests](../internal/catalog/catalog_test.go) | Live tests of every permission |
| T03, T10 | Not needed while each process has one user | **Required before HTTP is available (Phase 5)** |
| T04 | [Configuration tests](../internal/config/config_test.go), `TestRedirectsNeverReceiveTheToken`, `TestErrorsLeaveOutSecretsAndURLs` | Token rotation, and detecting a shared account |
| T05, T17 | [HTTP client tests](../internal/atlassian/client_test.go): addresses, redirects, proxies and certificates | Tests on a real network |
| T06 | `FuzzPathValues` | Real reverse proxies |
| T07 | [JQL tests](../internal/tools/jira/jql_test.go), `FuzzScopeJQL`, `TestSearchIsLimitedAndFiltered` | Jira's own JQL reader. CQL and AQL aren't used yet. |
| T08 | `TestApprovalsWorkOnceForOneExactAction`, `TestMCPClients`, [approval tests](../internal/approval/approval_test.go) | A shared store, and approval outside the MCP client |
| T09 | The "changed target" test, `TestPageEdits` | Live version conflicts. Comment deletion has no version check in its API. |
| T11 | `TestUnclearWritesAreNotRetried`, `TestRetries`, `TestCancelledWrites` | Live connection failures |
| T12 | `TestRateLimitStopsCalls`, `TestArgumentsMustBeClear`, `TestOversizedResultsFailWithoutBeingCut` | Load tests and slow-search tests |
| T13 | `TestAllowlistsUseTheActualTarget`, `TestResultsLeaveOutExtraDataAndKeepExactValues` | Data could still be inferred from response times |
| T14 | `TestAuditFailureStopsWrites`, `TestAuditLeavesOutContent`, `TestAuditFile` | Tamper-proof storage. If saving a final result fails, only the earlier attempt is certain to be recorded. |
| T15 | App packs can't be turned on (configuration tests) | Required in Phase 6 |
| T16 | [Spec tests](../internal/specs/specs_test.go) and [CI](../.github/workflows/ci.yml) | Container scans, signed releases and checksums for CI's command-line tools |
| T18 | `TestWebSudoIsReported` | **All live WebSudo behavior.** Detection looks for "websudo" in error responses, which may not be reliable. |

## Safety rules

Every release must follow these rules:

1. A model can't raise its own access level or turn on writes.
2. Every call uses the same policy checks, regardless of how the tool was found.
3. Destructive, high-impact and critical actions need human approval. If approval can't be trusted or completed, the action doesn't happen.
4. Atlassian's permission decision always applies.
5. Every write has a saved audit record before the request is sent.
6. Writes are never retried automatically.
7. No tool accepts a URL, HTTP method, arbitrary path, header or credential.

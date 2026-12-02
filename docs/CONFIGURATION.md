# Configuration

Set these as environment variables for each server. Each process connects to **one** Atlassian instance. The server won't start if a setting is unknown or invalid, and setting errors never include the value.

> [!WARNING]
> This is a **mock-tested preview**. Don't use it with production data.

## Required

| Setting | Description |
|---|---|
| `ATLAS_INSTANCE_ALIAS` | A short name shown in logs and approval requests, such as `jira-test` |
| `ATLAS_BASE_URL` | The full HTTPS URL, including any context path |
| `ATLAS_PRODUCT_VERSION` | Your exact version, such as `11.3.14`. **The server doesn't check this, so update it after each upgrade.** |
| `ATLAS_TOKEN_FILE` or `ATLAS_TOKEN` | A personal access token. Use one or the other. A file is safer: set its permissions to `0600`, or `0640` if a trusted group needs to read it. Keep it out of your MCP client settings. |

## Access

| Setting | Default | Description |
|---|---|---|
| `ATLAS_ACCESS_LEVEL` | `user` | `user`, `delegated`, `admin` or `sysadmin` |
| `ATLAS_ENABLE_ADMIN` | `false` | Must also be `true` for `admin`, and only for `admin` |
| `ATLAS_ENABLE_SYSADMIN` | `false` | Must also be `true` for `sysadmin`, and only for `sysadmin` |
| `ATLAS_TOOLSETS` | See below | A comma-separated list |
| `ATLAS_READ_ONLY` | `true` | Set to `false` to allow changes. Also requires `ATLAS_AUDIT_FILE`. |
| `ATLAS_APPROVAL_MODE` | `none` | `client` allows approval forms. **Use it only if you trust your MCP client to show every form to a person.** Any other client could approve its own actions. |
| `ATLAS_ALLOW_DESTRUCTIVE` | `false` | Works only with loopback test servers in this release |

| Server | Default toolsets | Other toolsets |
|---|---|---|
| `jira` | `issues`, `agile` | `projects`, `administration`, `system` |
| `jsm` | `requests` | `assets` |
| `confluence` | `content` | None |

**An access level doesn't limit the token itself.** If someone steals a token, they get all of that account's permissions. Give each access level its own Atlassian account, with only the permissions it needs. The servers can't tell if two processes use the same account.

## Allowlists

| Setting | Servers | Values |
|---|---|---|
| `ATLAS_PROJECT_ALLOWLIST` | `jira`, `jsm` | Current project keys, such as `ABC,XYZ` |
| `ATLAS_SPACE_ALLOWLIST` | `confluence` | Space keys |
| `ATLAS_ASSET_SCHEMA_ALLOWLIST` | `jsm` | Numeric schema IDs |

- **Not set, or `*` on its own:** no limit beyond the account's permissions.
- **Empty or invalid:** the server won't start.
- **Limits use the item's actual location.** If an issue moves to another project, the new project must be on the list.
- **Product-wide tools are turned off** because they can't follow these limits.
- **JSM and Assets have separate limits.** Setting only one turns off the other's tools.

## Other settings

| Setting | Default | Description |
|---|---|---|
| `ATLAS_AUDIT_FILE` | None | Full path to a private log file (`0600`). If it isn't set, audit records go to stderr. The file's folder must already exist. Plan how you'll rotate, store and protect this file. |
| `ATLAS_CA_FILE` | None | A PEM file with extra trusted certificates. Certificate checks can't be turned off. |
| `ATLAS_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `ATLAS_ALLOW_LOOPBACK_HTTP` | `false` | Allows HTTP to an address such as `127.0.0.1`, for tests only. `localhost` isn't accepted. |

These settings only accept the values shown in this release: `ATLAS_AUTH_MODE=pat`, `ATLAS_TRANSPORT=stdio` and `ATLAS_TOOL_MODE=toolsets`. `ATLAS_APP_PACKS` and `ATLAS_CRITICAL_TOOLS` must be empty or not set. Proxy settings such as `HTTPS_PROXY` are ignored, so the token isn't sent through a proxy.

## MCP client example

This starts a read-only Jira server. Client settings vary, so check your client's documentation.

```json
{
  "mcpServers": {
    "atlas-jira": {
      "command": "/absolute/path/to/atlas-jira",
      "env": {
        "ATLAS_INSTANCE_ALIAS": "jira-test",
        "ATLAS_BASE_URL": "https://jira.example.com/jira",
        "ATLAS_PRODUCT_VERSION": "11.3.14",
        "ATLAS_TOKEN_FILE": "/absolute/path/to/token"
      }
    }
  }
}
```

## Check your settings

These commands don't contact Atlassian or read the token file. Set the same environment variables first.

```bash
go run ./cmd/atlasctl validate-config jira
```

```bash
go run ./cmd/atlasctl list-tools jira
```

```bash
go run ./cmd/atlasctl explain-policy jira jira_comment_add
```

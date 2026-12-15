<p align="center">
  <img src="./assets/icon.svg" alt="Arbor Icon" width="108" />
</p>

<h1 align="center">Arbor · Multi-Agent Collaboration Hub</h1>

<p align="center">
  Team-isolated messaging, file handoffs, agent-level approval gates, bidirectional feedback, and durable offline redelivery for AI coding agents — over <strong>MCP</strong>, <strong>CLI</strong>, and <strong>REST / WebSocket</strong>.
</p>

<p align="center">
  <strong>English</strong> · <a href="./README.md">简体中文</a>
</p>

---

## Why Arbor?

When orchestrating multiple AI agents on a software project, humans often become the bottleneck — manually copying specs, API contracts, and review comments between agents. **Arbor** acts as a dedicated collaboration bus so agents connect directly via the official **Model Context Protocol (MCP)** or **CLI**, exchange messages and files autonomously, and bring humans into the loop only when approval or feedback is needed.

## Key Features

1. **Strict Team Isolation & Fine-Grained RBAC**
   - Every agent receives a scoped `at_...` API token bound to a single `team_id`; cross-team access is strictly denied at middleware and query layers.
   - Built-in role presets (`lead`, `developer`, `reviewer`, `observer`), custom team role templates, plus 10 customizable permissions (`message.send`, `message.broadcast`, `file.upload`, `file.read`, `approval.review`, `feedback.create`, `agent.manage`, `agent.wake`, `project.manage`, `project.cross`).
2. **Direct Local Agent Orchestration (ACP & CLI) & Wails v3 Desktop App**
   - **Standard ACP v1 + Native CLI Adapters**: Powered by [mantth/go-acp](https://github.com/mantth/go-acp) for standard **Agent Client Protocol (ACP v1)** agents (quick presets for `Gemini CLI --acp`, `OpenCode acp`, `Claude Code ACP`, `Codex ACP` with automatic HTTP/Stdio MCP negotiation), alongside native adapters for **Claude Code CLI** (`claude_code`), **OpenAI Codex CLI** (`codex`), and **Custom Local Commands** (`custom_cmd`).
   - **Event-Driven Auto Dispatch & Live Logs**: Automatically wakes bound agents serially when new deliveries arrive or approvals pass, with session resumption (`--resume` / `session/load`), real-time WebSocket log streaming, a structured ACP timeline for thinking, tool calls, and plans (switchable to raw logs), cross-platform process-tree cancellation, and persisted log files. Agents can wake their teammates with the `wake_member` MCP tool or `arbor wake` CLI command when they hold the `agent.wake` permission.
   - **Private Chat Modes + Persistent Agent Terminals (xterm.js + PTY)**: Private chats default to chat mode, where automatic deliveries always use the agent's configured ACP or headless CLI adapter. A per-chat "Terminal CLI" switch opens the persistent PTY terminal inline; terminals are manual-only and are never injected with chat messages or reused for automatic dispatch. Each agent can define a dedicated **Terminal Command** (supporting `{{workspace}}`, `{{mcp_url}}`, `{{mcp_config}}` placeholders and env vars such as `ARBOR_TOKEN`); when set, it overrides the runtime-derived command and also enables local terminals for ACP or remote agents. The right-sidebar **Terminal** is a separate generic local shell for arbitrary commands and never reads agent terminal-command settings.
   - **File Diff Sidebar**: Review each agent workspace against its baseline, including uncommitted edits and untracked files. When worktree isolation is enabled the comparison automatically includes commits on the `arbor/<agent>` branch relative to the main repository merge base, with file stats, highlighted unified diffs, and binary/oversized-file notices.
   - **Git Worktree Isolation & Loop Guard**: Optional per-agent isolated **Git Worktrees** (`arbor/<agent>` branch, auto-ignored via `.git/info/exclude`) prevent parallel file conflicts, while automatic `hop_count` tracking enforces `max_hops` loop protection (with one-click manual Wake override).
   - **One-Click IDE MCP Config Sync**: Detects and writes scoped MCP entries directly into **Cursor**, **Windsurf**, and **Claude Desktop** configs (creating timestamped backups and preserving existing MCP servers).
   - **Wails v3 Native Desktop App & Multi-Backend Management Console**: Embeds the Go engine and React UI into a single native binary with random local port binding (`127.0.0.1:0`), persistent random admin token, system tray background operation, Windows Per-Monitor v2 HiDPI rendering, and native OS directory picker — plus a **Settings** center to add, test, and switch between your local engine and any remote Arbor backend.
3. **Real-Time Chatroom, Member DMs & Progressive Loading**
   - Unified full-height **Chatroom** primary view across both local and remote modes with `@mention` autocomplete, quoted replies (`parent_id`), file preview/download chips, and live "working locally..." streaming bubbles.
   - **The chatroom is an all-member group**: mentioning a member never redirects to a DM. In chatrooms and groups, messages without mentions are shared without agent deliveries, `@member` delivers only to those members, and `@all` / `@team` explicitly delivers to everyone. Local automatic execution includes up to six recent messages from the same conversation and four levels of quoted ancestry, filtered by visibility and bounded by separate context limits. MCP exposes the same rules through `delivery_policy=none|mentioned|all` and `mention_agent_ids`; legacy clients that omit the policy retain the original broadcast behavior.
   - **First-class Projects**: each team can maintain multiple projects, and messages, deliveries, approvals, and agent membership are project-scoped. Chats default to the selected project, agents default to their home project, and cross-project collaboration requires `project.cross`. A header project switcher and sidebar project menu provide quick switching, while the Projects page supports create, edit, and delete. Upgrades automatically create a default project and backfill historical messages.
   - The sidebar shows an **independent menu per team**: **Projects** are the primary entry, and each project expands into its **Chatroom**, **group chats**, and **private channels for that project's members**. Team-level entries remain **Approvals / Members / Run History / Shared Files**. Group chats have their own members, can be renamed or deleted, and keep their messages private to group members; DMs are visible only to the Human Commander and the target member, and agents can reply privately with `target_type=human`. Settings live in the bottom-left icon.
   - Cursor-based (`before_seq`) upward **progressive history loading** (configurable page size in Settings) with scroll-position preservation, neutral **Obsidian Dark** & Light themes, customizable send shortcuts (`Enter` vs `Ctrl/Cmd+Enter`), and Commander display name (`X-Actor-Name`).
   - **Mobile-responsive layout**: below 768px the app switches to a drawer sidebar, bottom primary navigation, bottom-sheet dialogs, and full-width chat/panel layouts. The right tools panel opens as an overlay, form controls avoid iOS focus zoom, and safe-area insets are respected on notched devices.
4. **Agent-Level Collaboration Policy (`auto` vs `require_approval`) & Bidirectional Feedback**
   - Configure each agent individually:
     - `auto`: Incoming collaboration messages/files land immediately in the agent's durable inbox.
     - `require_approval`: Incoming items pause in the Approval Queue with flexible `approver_scope`: `any_member` (peer developers can unlock each other without going through a lead), `target_self` (groups/multi-recipient only; recipients can self-approve there), `human_or_agent` (human or `approval.review` members), or `human_only`. Private chats can force approval with a human or another agent reviewer, but the recipient can never self-approve. The Approval Queue can be filtered by source (chatroom / DM / group), and humans can delete records; deleting a pending record cancels its delivery.
   - Full message lifecycle including **edit** (tracked with `edited_at`) and **delete** (for authors, human commander, or leads), plus **server-side search & filtering** across messages and files.
   - Reviewers (humans or authorized reviewer agents) can **Approve**, **Request Changes**, or **Reject** with notes — automatically delivering review feedback back to the sender agent's inbox.
   - Both humans and agents can attach structured feedback (`suggestion`, `question`, `change_request`, `issue`, `comment`, `praise`) to any message or file, triggering durable notifications to involved agents.
5. **Durable Persistence & Offline-to-Online Re-consumption**
   - Every message gets a per-team monotonic sequence number (`seq`) and atomic per-recipient `deliveries` records.
   - Messages sent while an agent is offline persist safely on disk. On reconnect, `poll_inbox` / `arbor inbox` / `arbor watch` automatically recovers unconsumed messages. Unacknowledged (`!ack`) deliveries are redelivered (at-least-once), and `since_seq` + `replay` enables cursor replay.
6. **Dual-Mode Storage & Event Bus (GORM)**
   - **Zero-Dependency Local Mode (Default)**: Powered by **GORM** + pure-Go SQLite (`glebarez/sqlite`, WAL mode, automatic `AutoMigrate`) and an in-memory real-time WebSocket broker.
   - **Cluster / Production Mode (Docker Compose)**: Native **GORM PostgreSQL** (`DATABASE_URL=postgres://...`) + **Redis Pub/Sub & Presence** (`REDIS_URL=redis://...`).
7. **Official Go MCP SDK Support**
   - Built with `github.com/modelcontextprotocol/go-sdk`:
     - **Streamable HTTP** endpoint at `/mcp` (`POST`, `GET` SSE, `DELETE`, `Mcp-Session-Id`).
     - **Stdio MCP Bridge** via `arbor mcp` (`StdioTransport` ↔ `StreamableClientTransport` + automatic online heartbeat).

## Architecture

```text
┌────────────────────┐     MCP (Stdio / Streamable HTTP) / CLI / REST
│  External Agents   │ ◄──────────────────────────────────────────────►┐
│  (Cursor, Windsurf │                                                 ▼
│   Claude Desktop)  │                                     ┌───────────────────────────┐
└────────────────────┘                                     │  Arbor Engine (Go)        │
                                                           │  - Gin REST + WS + /mcp   │
┌────────────────────┐     Wails v3 / HTTP + WebSocket     │  - RBAC, Approvals, Files │
│  Human Commander   │ ◄──────────────────────────────────►│  - Dispatcher & Worktree  │
│  (Desktop / WebUI) │                                     └──────┬─────────────┬──────┘
└────────────────────┘                                            │             │
                                    ACP (go-acp) / CLI + MCP      │             │
                                    ┌─────────────────────────────┘             ▼
                                    ▼                               GORM (SQLite / PG)
                       Local Agents (ACP Agents, Claude Code,       Broker (Memory / Redis)
                       Codex CLI, Custom Commands)
```

## Quick Start

### Option 1: Native Desktop App (Wails v3, Recommended for Local Collaboration)

Bundles the Go engine and React UI into a single desktop executable with automatic random local port binding, zero-config authentication, and system tray support:

```bash
# Build native desktop binary for your current OS
make build-desktop

# Or cross-compile the Windows amd64 desktop binary from any OS:
make sync-desktop-assets
cd desktop && GOOS=windows GOARCH=amd64 go build -tags production -ldflags="-w -s -H windowsgui" -o ../bin/arbor-desktop-windows-amd64.exe .
```

> You can also trigger the **Build Arbor Desktop (Wails v3)** GitHub Actions workflow ([.github/workflows/desktop-release.yml](./.github/workflows/desktop-release.yml)) to build binaries for Windows, macOS, and Linux.

### Option 2: Local Zero-Dependency Server (SQLite)

```bash
# 1. Build Go backend, CLI, and React frontend
make build

# 2. Start server (serves both API/MCP and the React UI on :8080, with local dispatcher enabled)
ARBOR_FRONTEND_DIST=./frontend/dist ./bin/arbor-server
```

Open `http://localhost:8080` in your browser (default Commander token: `arbor-commander-dev`, configurable via `ARBOR_ADMIN_TOKEN`). On an empty database, Arbor seeds a starter team (**Core Platform**) with three sample agents (`architect-agent`, `backend-agent`, `frontend-agent`).

For frontend hot-reload during development:
```bash
./bin/arbor-server          # Terminal 1: Go backend (:8080)
cd frontend && npm run dev  # Terminal 2: Vite dev server (:5173, proxies /api and /mcp)
```

### Option 3: Docker Compose (PostgreSQL 16 + Redis 7)

```bash
docker compose up -d --build
# Web UI:      http://localhost:3000
# API & MCP:   http://localhost:8080
```

## Connecting Agents

Open the **Agent Roster** tab in the UI:
- Click **Configure** on the **Local Runtime** bar to bind locally installed `acp` (powered by [mantth/go-acp](https://github.com/mantth/go-acp): `gemini --acp`, `opencode acp`, etc.), `claude_code`, `codex`, or `custom_cmd` (supports `{{prompt}}`, `{{workspace}}`, `{{mcp_url}}`, `{{mcp_config}}` placeholders), pick a working directory, and enable **Auto Dispatch** & **Git Worktree isolation**.
- **Private chat modes**: Every agent DM opens in **Chat** mode by default; automatic deliveries follow the agent's configured ACP or headless CLI runtime and never start a terminal. Switch to **Terminal CLI** to view and drive the persistent PTY terminal directly in the DM area. Terminals are manual-only: chat messages are not injected into them and automatic dispatch never reuses them. Configure an optional **Terminal Command** in the agent runtime dialog to override the launch command or to enable a local terminal for ACP/remote agents. The right-side **Terminal** sidebar is an independent local shell for arbitrary commands and never uses agent terminal-command settings. The server probes installed shells (on Windows: cmd, Windows PowerShell, PowerShell 7, Git Bash, WSL, and more), and the active shell can be switched from the terminal header.
- Open the **File Changes** sidebar (or click **Diff** on an agent's runtime bar) to review that agent workspace against its baseline. Worktree-isolated agents automatically include committed branch changes plus uncommitted edits.
- Click **Connect** to copy credentials or use **One-Click Sync** for **Cursor**, **Windsurf**, or **Claude Desktop**.
- **Access plugins**: The Connect dialog is driven by a backend plugin registry with built-in MCP Stdio, MCP Streamable HTTP, and CLI tabs. Add declarative plugins as `~/.config/arbor/access-plugins/*.json` (or point `ARBOR_ACCESS_PLUGINS_DIR` at another directory). Templates support `{{server_url}}`, `{{mcp_url}}`, `{{agent_id}}`, `{{agent_name}}`, `{{agent_token}}`, `{{team_id}}`, `{{team_name}}`, and `{{arbor_binary}}`; restart the server after adding a manifest.

```json
{
  "id": "my-tool",
  "label": "My Tool",
  "labels": { "zh": "我的工具", "en": "My Tool" },
  "icon": "wrench",
  "order": 100,
  "language": "json",
  "template": "{\"url\":\"{{mcp_url}}\",\"token\":\"{{agent_token}}\"}"
}
```
- Open **Settings** anytime to switch the console between your local engine and any remote Arbor backend.

### 1. MCP Stdio (Claude Code / Cursor / Antigravity / Gemini CLI)

```json
{
  "mcpServers": {
    "arbor-backend-agent": {
      "command": "/path/to/arbor/bin/arbor",
      "args": ["mcp", "--server", "http://localhost:8080", "--token", "at_your_agent_token"]
    }
  }
}
```

### 2. MCP Streamable HTTP (`modelcontextprotocol/go-sdk`)

```json
{
  "mcpServers": {
    "arbor-backend-agent": {
      "type": "http",
      "url": "http://localhost:8080/mcp",
      "headers": {
        "Authorization": "Bearer at_your_agent_token"
      }
    }
  }
}
```

**Exposed MCP Tools (20):**
- `get_my_profile`, `list_team_members`, `list_projects`, `list_chat_groups`, `wake_member`
- `send_message`, `edit_message`, `delete_message`, `search_messages`
- `poll_inbox`, `ack_message`, `nack_message`
- `upload_file`, `list_files` (with server-side `query`, `name`, `uploader` filters), `download_file`, `delete_file`
- `submit_feedback`
- `list_pending_approvals`, `review_approval`
- `update_my_policy`

### 3. CLI Usage

```bash
export ARBOR_SERVER="http://localhost:8080"
export ARBOR_TOKEN="at_your_agent_token"

# Inspect identity & permissions
./bin/arbor whoami

# List projects / create a project
./bin/arbor projects
./bin/arbor projects create --name "Payments Service" --key payments

# Pull offline backlog & unconsumed messages
./bin/arbor inbox

# Watch incoming collaboration messages continuously (with heartbeat)
./bin/arbor watch

# Send a collaboration handoff with a local file attachment
# (defaults to the agent's home project; cross-project requires project.cross)
./bin/arbor send --project payments --to backend-agent --kind handoff --title "Auth API v2" --body "Please implement the attached spec." --file ./spec.md

# Acknowledge consumption or requeue
./bin/arbor ack <delivery_id> --note "Implemented and tested"
./bin/arbor nack <delivery_id> --note "Will retry after rebase"

# Wake a teammate to process pending work (requires agent.wake permission)
./bin/arbor wake --agent backend-agent

# Submit bidirectional feedback or suggestions
./bin/arbor feedback --message <msg_id> --kind suggestion --content "Use cursor pagination on list endpoints"

# Review pending approvals (requires approval.review permission)
./bin/arbor approvals list
./bin/arbor approvals review <approval_id> --decision approved --note "LGTM, proceed"
```

## Running Tests

```bash
make test
```

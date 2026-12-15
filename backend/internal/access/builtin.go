package access

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/songsong/arbor/backend/internal/runtime"
)

func registerBuiltinPlugins(reg *Registry) {
	reg.RegisterPlugin(pluginFunc{
		id:     "mcp-stdio",
		render: renderMCPStdio,
	})
	reg.RegisterPlugin(pluginFunc{
		id:     "mcp-http",
		render: renderMCPHTTP,
	})
	reg.RegisterPlugin(pluginFunc{
		id:     "cli",
		render: renderCLI,
	})
}

type pluginFunc struct {
	id     string
	render func(RenderContext) (PluginConfig, error)
}

func (p pluginFunc) ID() string {
	return p.id
}

func (p pluginFunc) Render(ctx RenderContext) (PluginConfig, error) {
	return p.render(ctx)
}

func renderMCPStdio(ctx RenderContext) (PluginConfig, error) {
	serverKey := "arbor-" + runtime.SanitizeServerKey(ctx.Agent.Name)
	cfg := map[string]any{
		"mcpServers": map[string]any{
			serverKey: map[string]any{
				"command": ctx.BinaryPath,
				"args":    []string{"mcp", "--server", ctx.ServerURL, "--token", ctx.Agent.Token},
			},
		},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return PluginConfig{}, err
	}
	return PluginConfig{
		ID:       "mcp-stdio",
		Label:    localized(ctx.Lang, "MCP Stdio（推荐）", "MCP (stdio)"),
		Icon:     "plug",
		Order:    10,
		Language: "json",
		Content:  string(raw),
	}, nil
}

func renderMCPHTTP(ctx RenderContext) (PluginConfig, error) {
	serverKey := "arbor-" + runtime.SanitizeServerKey(ctx.Agent.Name)
	cfg := map[string]any{
		"mcpServers": map[string]any{
			serverKey: map[string]any{
				"type": "http",
				"url":  ctx.MCPURL,
				"headers": map[string]string{
					"Authorization": "Bearer " + ctx.Agent.Token,
				},
			},
		},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return PluginConfig{}, err
	}
	return PluginConfig{
		ID:       "mcp-http",
		Label:    localized(ctx.Lang, "MCP Streamable HTTP", "MCP (HTTP)"),
		Icon:     "globe",
		Order:    20,
		Language: "json",
		Content:  string(raw),
	}, nil
}

func renderCLI(ctx RenderContext) (PluginConfig, error) {
	bin := commandPath(ctx.BinaryPath)
	server := ctx.ServerURL
	token := ctx.Agent.Token

	var content string
	if ctx.Lang == "en" {
		content = fmt.Sprintf(`# Set environment variables once
export ARBOR_SERVER="%s"
export ARBOR_TOKEN="%s"

# 1. Pull offline backlog & unconsumed messages
%s inbox

# 2. Watch incoming messages with online heartbeat
%s watch

# 3. List team projects (messages default to your home project)
%s projects

# 4. Send collaboration handoff with a file attachment
%s send --to @team --kind doc_sync --title "API Contract v2" --body "Updated OpenAPI spec" --file ./spec.md

# 5. Acknowledge (ACK) or requeue (NACK)
%s ack <delivery_id> --note "Implemented and tested"

# 6. Wake another member so they process pending work
%s wake --agent backend-agent

# 7. Search messages/files or submit bidirectional feedback
%s search --q "OpenAPI"
%s feedback --message <message_id> --kind suggestion --content "Add cursor pagination"`,
			server, token, bin, bin, bin, bin, bin, bin, bin, bin)
	} else {
		content = fmt.Sprintf(`# 配置环境变量（仅需配置一次）
export ARBOR_SERVER="%s"
export ARBOR_TOKEN="%s"

# 1. 拉取离线积压与未消费消息（自动恢复离线期间的投递）
%s inbox

# 2. 持续监听新协作消息并保持在线心跳
%s watch

# 3. 查看团队项目（消息默认使用 Agent 归属项目）
%s projects

# 4. 投递协作消息与附件给团队成员
%s send --to @team --kind doc_sync --title "接口契约更新" --body "已更新 OpenAPI 文档" --file ./spec.md

# 5. 确认消费 (ACK) 或 退回重消费 (NACK)
%s ack <delivery_id> --note "已完成代码实现"

# 6. 主动唤醒其他成员处理待办
%s wake --agent backend-agent

# 7. 服务端检索消息或提交双向反馈建议
%s search --q "OpenAPI"
%s feedback --message <message_id> --kind suggestion --content "建议增加分页参数"`,
			server, token, bin, bin, bin, bin, bin, bin, bin, bin)
	}

	return PluginConfig{
		ID:       "cli",
		Label:    localized(ctx.Lang, "CLI 命令行", "CLI"),
		Icon:     "terminal",
		Order:    30,
		Language: "bash",
		Content:  content,
	}, nil
}

func localized(lang, zh, en string) string {
	if lang == "en" {
		return en
	}
	return zh
}

func commandPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "arbor"
	}
	if strings.ContainsAny(path, " \t'\"") {
		return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
	}
	return path
}

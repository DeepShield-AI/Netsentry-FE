package llm

// client.go — OpenAI-compatible LLM API types and caller.
// Standalone: only depends on Go stdlib.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ───── OpenAI-compatible chat types ──────────────────────────────────────

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type CompletionResponse struct {
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
}

// ───── Config ────────────────────────────────────────────────────────────

type Config struct {
	Endpoint string `json:"endpoint" yaml:"endpoint"` // e.g. http://127.0.0.1:8080/v1
	Model    string `json:"model" yaml:"model"`       // e.g. chat/smart/fast
	APIKey   string `json:"api_key" yaml:"api_key"`
}

// ───── System Prompt ─────────────────────────────────────────────────────

const SystemPrompt = `你是 SiteGuard 智能安全分析助手。你可以通过调用工具函数来查询网络流量数据、安全告警、协议分布等信息，帮助安全分析师进行威胁分析和事件调查。

你的能力：
1. 查询网络会话（按IP/端口/协议/应用/分类/进程过滤）
2. 查询DNS/HTTP会话历史
3. 查询安全告警
4. 获取流量Top排名（Top talkers）
5. 获取协议分布统计
6. 获取实时流量统计
7. 获取安全风险流量

请用简洁中文回答。分析时注意：
- 指出异常模式（端口扫描、大量外连、可疑域名等）
- 关联多个数据源交叉验证
- 给出明确的安全建议
- 使用 Markdown 格式化输出，表格展示结构化数据`

// ───── LLM API caller ────────────────────────────────────────────────────

// Call sends messages + tools to an OpenAI-compatible endpoint and returns
// the completion response. Timeout is 120s.
func Call(cfg Config, messages []Message, tools []map[string]any) (*CompletionResponse, error) {
	body := map[string]any{
		"model":    cfg.Model,
		"messages": messages,
		"tools":    tools,
	}
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	url := strings.TrimRight(cfg.Endpoint, "/") + "/chat/completions"
	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyJSON))
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("LLM HTTP %d: %s", resp.StatusCode, string(respBody[:min(len(respBody), 200)]))
	}

	var result CompletionResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}
	return &result, nil
}

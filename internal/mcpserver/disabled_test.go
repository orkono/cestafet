package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orkono/cestafet/internal/core"
)

// A disabled session's MCP server answers every tool with the opt-out message,
// without a database and without any "please ack" text.
func TestDisabledServerRefusesEveryTool(t *testing.T) {
	ctx := context.Background()
	srv := mcp.NewServer(&mcp.Implementation{Name: "cestafet", Version: "test"}, nil)
	NewDisabled().register(srv)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) == 0 {
		t.Fatalf("list tools: %v, %v", tools, err)
	}
	args := map[string]map[string]any{
		"notify":        {"body": "hi", "on_behalf_of_user": false},
		"ack":           {"notice_id": 1},
		"notice_status": {"notice_id": 1},
		"introduce":     {"summary": "x"},
		"lift":          {"rule_id": 1, "on_behalf_of_user": false},
		"project":       {},
		"leave_project": {"location": "x"},
	}
	for _, tool := range tools.Tools {
		in := args[tool.Name]
		if in == nil {
			in = map[string]any{}
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: in})
		if err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		text := resultText(res)
		if !res.IsError || !strings.Contains(text, core.DisabledMessage) {
			t.Errorf("%s: isError=%v text=%q, want the opt-out message", tool.Name, res.IsError, text)
		}
		if strings.Contains(strings.ToLower(text), "ack") {
			t.Errorf("%s: a disabled session is asked to ack: %q", tool.Name, text)
		}
	}
}

func resultText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

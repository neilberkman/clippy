package main

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/neilberkman/clippy/cmd/clippy/mcp"
	"github.com/neilberkman/clippy/pkg/clipboard"
)

func TestCopySlackMCPNativeTables(t *testing.T) {
	metadata, err := mcpserver.DefaultServerMetadata()
	if err != nil {
		t.Fatal(err)
	}
	spec := metadata.ToolMap()["copy_slack"]

	client, err := mcpclient.NewStdioMCPClient("./clippy_test", nil, "mcp-server")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var initialize mcp.InitializeRequest
	initialize.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initialize.Params.ClientInfo = mcp.Implementation{Name: "clippy-test", Version: "1"}
	initialized, err := client.Initialize(ctx, initialize)
	if err != nil {
		t.Fatal(err)
	}
	if initialized.Instructions != metadata.Instructions {
		t.Errorf("initialize instructions = %q, want %q", initialized.Instructions, metadata.Instructions)
	}

	tools, err := client.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(tools.Tools, func(tool mcp.Tool) bool { return tool.Name == "copy_slack" })
	if index < 0 {
		t.Fatal("copy_slack is not registered")
	}
	tool := tools.Tools[index]
	if tool.Description != spec.Description {
		t.Errorf("runtime description does not match metadata: %s", tool.Description)
	}
	for _, param := range spec.Params {
		property, ok := tool.InputSchema.Properties[param.Name].(map[string]any)
		if !ok || property["type"] != param.Type || property["description"] != param.Description {
			t.Errorf("runtime %s schema = %+v, metadata = %+v", param.Name, property, param)
		}
	}
	property, _ := tool.InputSchema.Properties["expected_native_tables"].(map[string]any)
	if property["type"] != "integer" || property["minimum"] != float64(0) {
		t.Errorf("expected_native_tables schema = %+v", property)
	}
	if len(tool.InputSchema.Properties) != len(spec.Params) {
		t.Errorf("runtime registers %d parameters, metadata describes %d", len(tool.InputSchema.Properties), len(spec.Params))
	}

	if err := clipboard.CopyText("keep this"); err != nil {
		t.Fatal(err)
	}
	var request mcp.CallToolRequest
	request.Params.Name = "copy_slack"
	request.Params.Arguments = map[string]any{
		"markdown":               "| a | b |\n|---|---|\n| 1 | 2 |\n\n| c | d |\n|---|---|\n| 3 | 4 |",
		"expected_native_tables": 1,
	}
	response, err := client.CallTool(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if !response.IsError {
		t.Error("a native table count mismatch succeeded")
	}
	var result struct {
		Copied     bool `json:"copied"`
		Formatting struct {
			Tables       int `json:"tables"`
			NativeTables int `json:"native_tables"`
		} `json:"formatting"`
	}
	if err := json.Unmarshal([]byte(response.Content[0].(mcp.TextContent).Text), &result); err != nil {
		t.Fatal(err)
	}
	if result.Copied || result.Formatting.Tables != 2 || result.Formatting.NativeTables != 2 {
		t.Errorf("result = %+v", result)
	}
	if text, _ := clipboard.GetText(); text != "keep this" {
		t.Errorf("clipboard changed to %q", text)
	}
}

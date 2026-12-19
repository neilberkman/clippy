package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/neilberkman/clippy"
)

func TestCopySlackPreviewAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     map[string]any
		wantErr  bool
		wantCode int
	}{
		{"preview padded code block", map[string]any{"markdown": "```\n  a  b\n  c  d\n```", "preview": true, "expected_code_blocks": 1}, false, 1},
		{"preview without new options", map[string]any{"markdown": "text", "preview": true}, false, 0},
		{"count mismatch", map[string]any{"markdown": "`code`", "expected_code_blocks": 1}, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request mcp.CallToolRequest
			request.Params.Arguments = tc.args
			response, err := handleCopySlack(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if response.IsError != tc.wantErr {
				t.Errorf("IsError = %v, want %v", response.IsError, tc.wantErr)
			}
			var result struct {
				CopyResult
				clippy.SlackCopyResult
			}
			if err := json.Unmarshal([]byte(response.Content[0].(mcp.TextContent).Text), &result); err != nil {
				t.Fatal(err)
			}
			if result.Success == tc.wantErr || result.Copied || result.Formatting.CodeBlocks != tc.wantCode {
				t.Errorf("unexpected result: %+v", result)
			}
			if !strings.Contains(result.Message, "clipboard unchanged") {
				t.Errorf("result did not explain clipboard state: %s", result.Message)
			}
		})
	}
}

func TestCopySlackRejectsInvalidArguments(t *testing.T) {
	for _, args := range []map[string]any{
		{"markdown": " "},
		{"markdown": "text", "preview": "true"},
		{"markdown": "text", "expected_code_blocks": 0.5},
		{"markdown": "text", "expected_code_blocks": -1},
		{"markdown": "text", "expected_native_tables": -1},
		{"markdown": "text", "expected_native_tables": 1.5},
		{"markdown": "text", "expected_native_tables": "1"},
	} {
		var request mcp.CallToolRequest
		request.Params.Arguments = args
		response, err := handleCopySlack(context.Background(), request)
		if err != nil || !response.IsError {
			t.Errorf("args %+v: response = %+v, error = %v", args, response, err)
		}
	}
}

func TestCopySlackChecksNativeTables(t *testing.T) {
	twoTables := "| a | b |\n|---|---|\n| 1 | 2 |\n\n| c | d |\n|---|---|\n| 3 | 4 |"
	for _, tc := range []struct {
		name     string
		args     map[string]any
		wantErr  bool
		flattens []int
	}{
		{"two native tables", map[string]any{"markdown": twoTables, "preview": true, "expected_native_tables": 2}, false, nil},
		{"table in a list", map[string]any{"markdown": "- item\n\n  | a |\n  |---|\n  | 1 |\n\n| b |\n|---|\n| 2 |", "preview": true, "expected_native_tables": 2}, true, []int{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request mcp.CallToolRequest
			request.Params.Arguments = tc.args
			response, err := handleCopySlack(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if response.IsError != tc.wantErr {
				t.Errorf("IsError = %v, want %v", response.IsError, tc.wantErr)
			}
			var result struct {
				CopyResult
				clippy.SlackCopyResult
			}
			if err := json.Unmarshal([]byte(response.Content[0].(mcp.TextContent).Text), &result); err != nil {
				t.Fatal(err)
			}
			if result.Copied || !strings.Contains(result.Message, "clipboard unchanged") {
				t.Errorf("unexpected result: %+v", result)
			}
			var flattened []int
			for _, warning := range result.Warnings {
				if warning.Code == "table_flattened" {
					flattened = append(flattened, warning.Table)
					if warning.Reason != "in_list" {
						t.Errorf("reason = %q, want in_list", warning.Reason)
					}
				}
			}
			if len(flattened) != len(tc.flattens) || (len(flattened) > 0 && flattened[0] != tc.flattens[0]) {
				t.Errorf("flattened tables = %v, want %v", flattened, tc.flattens)
			}
		})
	}
}

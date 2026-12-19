package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTempJSON(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "override.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp json: %v", err)
	}
	return path
}

func findToolParam(tool ToolSpec, name string) (ToolParamSpec, bool) {
	for _, param := range tool.Params {
		if param.Name == name {
			return param, true
		}
	}
	return ToolParamSpec{}, false
}

func TestDefaultServerMetadataLoads(t *testing.T) {
	metadata, err := DefaultServerMetadata()
	if err != nil {
		t.Fatalf("DefaultServerMetadata: %v", err)
	}
	if len(metadata.Tools) == 0 {
		t.Fatalf("expected default tools")
	}
	if !strings.Contains(metadata.Instructions, "copy_slack") || !strings.Contains(metadata.Instructions, "native Slack tables") {
		t.Fatalf("server instructions do not mention Slack tables: %q", metadata.Instructions)
	}

	toolMap := metadata.ToolMap()
	copyTool, ok := toolMap["clipboard_copy"]
	if !ok {
		t.Fatalf("expected clipboard_copy tool")
	}
	if _, ok := findToolParam(copyTool, "text"); !ok {
		t.Fatalf("expected clipboard_copy text param")
	}
	filesParam, ok := findToolParam(copyTool, "files")
	if !ok {
		t.Fatalf("expected clipboard_copy files param")
	}
	if filesParam.Type != "array" {
		t.Fatalf("expected files param to be type array, got %q", filesParam.Type)
	}

	copyEmailTool, ok := toolMap["copy_email"]
	if !ok {
		t.Fatalf("expected copy_email tool")
	}
	for _, name := range []string{"markdown", "salutation", "body_markdown", "signoff"} {
		if _, ok := findToolParam(copyEmailTool, name); !ok {
			t.Fatalf("expected copy_email %s param", name)
		}
	}
	markdownParam, _ := findToolParam(copyEmailTool, "markdown")
	if markdownParam.Required {
		t.Fatalf("expected copy_email markdown param to be optional for structured email input")
	}
}

func TestCopyTeamsMetadata(t *testing.T) {
	metadata, err := DefaultServerMetadata()
	if err != nil {
		t.Fatal(err)
	}
	tool, ok := metadata.ToolMap()["copy_teams"]
	if !ok {
		t.Fatal("expected copy_teams tool")
	}
	param, ok := findToolParam(tool, "markdown")
	if !ok || !param.Required || param.Type != "string" || len(tool.Params) != 1 {
		t.Fatalf("expected one required markdown string, got %+v", tool.Params)
	}

	path := writeTempJSON(t, `[{"name":"copy_teams","description":"Teams override","parameters":{"properties":{"markdown":{"description":"Markdown override"}}}}]`)
	metadata, err = LoadServerMetadata(ServerOptions{ToolsPath: path})
	if err != nil {
		t.Fatal(err)
	}
	tool = metadata.ToolMap()["copy_teams"]
	param, ok = findToolParam(tool, "markdown")
	if !ok || tool.Description != "Teams override" || param.Description != "Markdown override" || !param.Required {
		t.Fatalf("Teams overrides lost metadata: %+v", tool)
	}
}

func TestLoadServerMetadataPartialToolOverride(t *testing.T) {
	override := `[
  {
    "name": "clipboard_copy",
    "parameters": {
      "properties": {
        "text": {"description": "New text description"}
      }
    }
  }
]`
	path := writeTempJSON(t, override)

	metadata, err := LoadServerMetadata(ServerOptions{ToolsPath: path})
	if err != nil {
		t.Fatalf("LoadServerMetadata: %v", err)
	}

	copyTool := metadata.ToolMap()["clipboard_copy"]
	param, ok := findToolParam(copyTool, "text")
	if !ok {
		t.Fatalf("expected clipboard_copy text param")
	}
	if param.Description != "New text description" {
		t.Fatalf("expected updated description, got %q", param.Description)
	}
}

func TestLoadServerMetadataStrictToolOverrideMissingParams(t *testing.T) {
	override := `[
  {
    "name": "clipboard_copy",
    "description": "Only description"
  }
]`
	path := writeTempJSON(t, override)

	_, err := LoadServerMetadata(ServerOptions{ToolsPath: path, StrictMetadata: true})
	if err == nil {
		t.Fatalf("expected strict metadata error")
	}
}

func TestLoadServerMetadataToolRequiredMismatch(t *testing.T) {
	override := `[
  {
    "name": "buffer_copy",
    "parameters": {
      "required": []
    }
  }
]`
	path := writeTempJSON(t, override)

	_, err := LoadServerMetadata(ServerOptions{ToolsPath: path})
	if err == nil {
		t.Fatalf("expected required mismatch error")
	}
}

func TestLoadServerMetadataPartialPromptOverride(t *testing.T) {
	override := `[
  {
    "name": "copy-recent-download",
    "description": "Copy recent downloads quickly"
  }
]`
	path := writeTempJSON(t, override)

	metadata, err := LoadServerMetadata(ServerOptions{PromptsPath: path})
	if err != nil {
		t.Fatalf("LoadServerMetadata: %v", err)
	}

	prompt := metadata.PromptMap()["copy-recent-download"]
	if prompt.Description != "Copy recent downloads quickly" {
		t.Fatalf("expected updated prompt description, got %q", prompt.Description)
	}
}

func TestLoadServerMetadataStrictPromptOverrideMissingArgs(t *testing.T) {
	override := `[
  {
    "name": "copy-recent-download",
    "description": "Copy recent downloads quickly"
  }
]`
	path := writeTempJSON(t, override)

	_, err := LoadServerMetadata(ServerOptions{PromptsPath: path, StrictMetadata: true})
	if err == nil {
		t.Fatalf("expected strict metadata error")
	}
}

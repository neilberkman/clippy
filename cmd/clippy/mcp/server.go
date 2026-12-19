package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/neilberkman/clippy"
	"github.com/neilberkman/clippy/cmd/internal/common"
	"github.com/neilberkman/clippy/pkg/recent"
)

// CopyArgs defines arguments for the copy tool
type CopyArgs struct {
	Text      string   `json:"text,omitempty" jsonschema:"description=Text content to copy to clipboard"`
	File      string   `json:"file,omitempty" jsonschema:"description=File path to copy to clipboard"`
	Files     []string `json:"files,omitempty" jsonschema:"description=Multiple file paths to copy as references in a single clipboard operation"`
	ForceText string   `json:"force_text,omitempty" jsonschema:"description=Set to 'true' to force copying file content as text (only used with 'file' parameter)"`
}

// CopyEmailArgs defines arguments for the Gmail-ready rich email tool.
type CopyEmailArgs struct {
	Markdown     string `json:"markdown,omitempty" jsonschema:"description=Complete email body written in Markdown (legacy compatibility form)"`
	Salutation   string `json:"salutation,omitempty" jsonschema:"description=Opening salutation, kept tight against the body"`
	BodyMarkdown string `json:"body_markdown,omitempty" jsonschema:"description=Email body written in Markdown"`
	Signoff      string `json:"signoff,omitempty" jsonschema:"description=Closing and signature, using newlines where line breaks should remain"`
}

// CopyTeamsArgs defines arguments for the Teams-ready rich message tool.
type CopyTeamsArgs struct {
	Markdown string `json:"markdown"`
}

// CopySlackArgs defines arguments for the native Slack message tool.
type CopySlackArgs struct {
	Markdown             string `json:"markdown"`
	Preview              bool   `json:"preview,omitempty"`
	ExpectedCodeBlocks   *int   `json:"expected_code_blocks,omitempty"`
	ExpectedNativeTables *int   `json:"expected_native_tables,omitempty"`
}

// PasteArgs defines arguments for the paste tool
type PasteArgs struct {
	Destination string `json:"destination,omitempty" jsonschema:"description=Directory to paste files to (defaults to current directory)"`
}

// BufferCutArgs defines arguments for buffer_cut tool
type BufferCutArgs struct {
	File      string `json:"file" jsonschema:"description=File path to cut from (required)"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"description=Starting line number (1-indexed, omit for entire file)"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"description=Ending line number (inclusive, omit for entire file)"`
}

// RecentDownloadsArgs defines arguments for the recent downloads tool
type RecentDownloadsArgs struct {
	Count    int    `json:"count,omitempty" jsonschema:"description=Number of recent files to return (default: 10)"`
	Duration string `json:"duration,omitempty" jsonschema:"description=Time duration to look back (e.g. 5m, 1h)"`
}

// CopyResult defines the result of a copy operation
type CopyResult struct {
	Success bool   `json:"success"`
	Type    string `json:"type,omitempty" jsonschema:"description=Type of content copied (text or file)"`
	Message string `json:"message,omitempty"`
}

// PasteResult defines the result of a paste operation
type PasteResult struct {
	Success bool     `json:"success"`
	Files   []string `json:"files,omitempty" jsonschema:"description=List of files that were pasted"`
	Text    string   `json:"text,omitempty" jsonschema:"description=Text content that was pasted"`
	Message string   `json:"message,omitempty"`
}

// RecentFile represents a recent download
type RecentFile struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// AgentBuffer represents an in-memory clipboard buffer for agent use
// Stores actual file bytes, not generated tokens
type AgentBuffer struct {
	Content     []byte `json:"-"`               // Raw bytes from file
	Lines       int    `json:"lines,omitempty"` // Number of lines copied
	SourceFile  string `json:"source_file,omitempty"`
	SourceRange string `json:"source_range,omitempty"` // e.g. "17-23" or "all"
}

// BufferCopyArgs defines arguments for buffer_copy tool
type BufferCopyArgs struct {
	File      string `json:"file" jsonschema:"description=File path to copy from (required)"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"description=Starting line number (1-indexed, omit for entire file)"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"description=Ending line number (inclusive, omit for entire file)"`
}

// BufferPasteArgs defines arguments for buffer_paste tool
type BufferPasteArgs struct {
	File   string `json:"file" jsonschema:"description=Target file path (required)"`
	Mode   string `json:"mode,omitempty" jsonschema:"description=Paste mode: 'append' (default), 'insert', or 'replace'"`
	AtLine int    `json:"at_line,omitempty" jsonschema:"description=Line number for insert/replace mode (1-indexed)"`
	ToLine int    `json:"to_line,omitempty" jsonschema:"description=End line for replace mode (inclusive, required for replace)"`
}

// BufferResult defines the result of buffer operations
type BufferResult struct {
	Success     bool   `json:"success"`
	Message     string `json:"message,omitempty"`
	Lines       int    `json:"lines,omitempty"`
	SourceFile  string `json:"source_file,omitempty"`
	SourceRange string `json:"source_range,omitempty"`
}

// StartServer starts the MCP server.
func StartServer() error {
	return StartServerWithOptions(ServerOptions{})
}

// StartServerWithOptions starts the MCP server with optional metadata overrides.
func StartServerWithOptions(opts ServerOptions) error {
	metadata, err := LoadServerMetadata(opts)
	if err != nil {
		return err
	}

	toolSpecs := metadata.ToolMap()
	promptSpecs := metadata.PromptMap()

	copySpec, err := requireToolSpec(toolSpecs, "clipboard_copy")
	if err != nil {
		return err
	}
	copyEmailSpec, err := requireToolSpec(toolSpecs, "copy_email")
	if err != nil {
		return err
	}
	copyTeamsSpec, err := requireToolSpec(toolSpecs, "copy_teams")
	if err != nil {
		return err
	}
	copySlackSpec, err := requireToolSpec(toolSpecs, "copy_slack")
	if err != nil {
		return err
	}
	pasteSpec, err := requireToolSpec(toolSpecs, "clipboard_paste")
	if err != nil {
		return err
	}
	recentSpec, err := requireToolSpec(toolSpecs, "get_recent_downloads")
	if err != nil {
		return err
	}
	bufferCopySpec, err := requireToolSpec(toolSpecs, "buffer_copy")
	if err != nil {
		return err
	}
	bufferPasteSpec, err := requireToolSpec(toolSpecs, "buffer_paste")
	if err != nil {
		return err
	}
	bufferCutSpec, err := requireToolSpec(toolSpecs, "buffer_cut")
	if err != nil {
		return err
	}
	bufferListSpec, err := requireToolSpec(toolSpecs, "buffer_list")
	if err != nil {
		return err
	}

	copyPromptSpec, err := requirePromptSpec(promptSpecs, "copy-recent-download")
	if err != nil {
		return err
	}
	pastePromptSpec, err := requirePromptSpec(promptSpecs, "paste-here")
	if err != nil {
		return err
	}

	// Create MCP server
	s := server.NewMCPServer(
		"Clippy MCP Server",
		common.Version,
		server.WithInstructions(metadata.Instructions),
	)

	// Create agent clipboard buffer (persists for the session)
	// Stores raw file bytes for true copy/paste without token regeneration
	agentBuffer := &AgentBuffer{
		Content: []byte{},
	}

	// Define copy tool
	copyTextDesc, err := toolParamDescription(copySpec, "text")
	if err != nil {
		return err
	}
	copyFileDesc, err := toolParamDescription(copySpec, "file")
	if err != nil {
		return err
	}
	copyFilesDesc, err := toolParamDescription(copySpec, "files")
	if err != nil {
		return err
	}
	copyForceTextDesc, err := toolParamDescription(copySpec, "force_text")
	if err != nil {
		return err
	}

	copyTool := mcp.NewTool(
		"clipboard_copy",
		mcp.WithDescription(copySpec.Description),
		mcp.WithString("text", mcp.Description(copyTextDesc)),
		mcp.WithString("file", mcp.Description(copyFileDesc)),
		mcp.WithArray("files", mcp.WithStringItems(), mcp.Description(copyFilesDesc)),
		mcp.WithString("force_text", mcp.Description(copyForceTextDesc)),
	)

	// Add copy tool handler
	s.AddTool(copyTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args CopyArgs
		argsBytes, _ := json.Marshal(request.Params.Arguments)
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}

		// Exactly one of text, file, files must be provided.
		modes := 0
		if args.Text != "" {
			modes++
		}
		if args.File != "" {
			modes++
		}
		if len(args.Files) > 0 {
			modes++
		}
		if modes == 0 {
			return nil, fmt.Errorf("provide one of text, file, or files to copy")
		}
		if modes > 1 {
			return nil, fmt.Errorf("provide only one of text, file, or files (got multiple)")
		}

		var result CopyResult

		switch {
		case args.Text != "":
			err := clippy.CopyText(args.Text)
			if err != nil {
				result = CopyResult{
					Success: false,
					Message: fmt.Sprintf("Failed to copy text: %v", err),
				}
			} else {
				result = CopyResult{
					Success: true,
					Type:    "text",
					Message: fmt.Sprintf("Copied %d characters to clipboard", len(args.Text)),
				}
			}

		case args.File != "":
			absPath, err := filepath.Abs(args.File)
			if err != nil {
				return nil, fmt.Errorf("invalid file path: %w", err)
			}
			if _, err := os.Stat(absPath); os.IsNotExist(err) {
				return nil, fmt.Errorf("file not found: %s", absPath)
			}

			forceText := args.ForceText == "true" || args.ForceText == "1"
			copyResult, err := clippy.CopyWithResultAndMode(absPath, forceText)
			if err != nil {
				result = CopyResult{
					Success: false,
					Message: fmt.Sprintf("Failed to copy file: %v", err),
				}
			} else {
				typeStr := "file"
				if copyResult.AsText {
					typeStr = "text content"
				}
				result = CopyResult{
					Success: true,
					Type:    typeStr,
					Message: fmt.Sprintf("Copied %s as %s", filepath.Base(absPath), typeStr),
				}
			}

		case len(args.Files) > 0:
			if args.ForceText != "" {
				return nil, fmt.Errorf("force_text is not supported with the 'files' parameter")
			}
			absPaths := make([]string, 0, len(args.Files))
			for _, p := range args.Files {
				if p == "" {
					return nil, fmt.Errorf("files contains an empty path")
				}
				absPath, err := filepath.Abs(p)
				if err != nil {
					return nil, fmt.Errorf("invalid file path %q: %w", p, err)
				}
				if _, err := os.Stat(absPath); os.IsNotExist(err) {
					return nil, fmt.Errorf("file not found: %s", absPath)
				}
				absPaths = append(absPaths, absPath)
			}
			if err := clippy.CopyMultiple(absPaths); err != nil {
				result = CopyResult{
					Success: false,
					Message: fmt.Sprintf("Failed to copy files: %v", err),
				}
			} else {
				result = CopyResult{
					Success: true,
					Type:    "files",
					Message: fmt.Sprintf("Copied %d file references to clipboard", len(absPaths)),
				}
			}
		}

		// Convert result to JSON for response
		resultJSON, _ := json.Marshal(result)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	copyEmailTool := mcp.NewTool(
		"copy_email",
		mcp.WithDescription(copyEmailSpec.Description),
		mcp.WithTitleAnnotation("Copy Gmail-ready email"),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithString("markdown", mcp.Description("Complete email body in Markdown (legacy compatibility form)")),
		mcp.WithString("salutation", mcp.Description("Opening salutation, kept tight against the body")),
		mcp.WithString("body_markdown", mcp.Description("Email body in Markdown; use with salutation and signoff for explicit structure")),
		mcp.WithString("signoff", mcp.Description("Closing and signature; newlines are preserved")),
	)

	// Add Gmail-ready email copy handler. This writes the clipboard only; it
	// never addresses or sends a message.
	s.AddTool(copyEmailTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args CopyEmailArgs
		argsBytes, _ := json.Marshal(request.Params.Arguments)
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		structured := strings.TrimSpace(args.Salutation) != "" || strings.TrimSpace(args.BodyMarkdown) != "" || strings.TrimSpace(args.Signoff) != ""
		if structured && strings.TrimSpace(args.Markdown) != "" {
			return nil, fmt.Errorf("use either markdown or the structured salutation/body_markdown/signoff fields, not both")
		}
		if structured && strings.TrimSpace(args.BodyMarkdown) == "" {
			return nil, fmt.Errorf("body_markdown is required when using structured email fields")
		}
		if !structured && strings.TrimSpace(args.Markdown) == "" {
			return nil, fmt.Errorf("markdown or structured email fields are required")
		}

		copyOperation := func() error {
			if structured {
				return clippy.CopyEmail(args.Salutation, args.BodyMarkdown, args.Signoff)
			}
			return clippy.CopyMarkdown(args.Markdown)
		}
		characterCount := utf8.RuneCountInString(args.Markdown)
		if structured {
			characterCount = utf8.RuneCountInString(args.Salutation + args.BodyMarkdown + args.Signoff)
		}

		result := CopyResult{
			Success: true,
			Type:    "rich_email",
			Message: fmt.Sprintf("Copied %d characters as Gmail-ready rich email content; paste with Command-V", characterCount),
		}
		if err := copyOperation(); err != nil {
			result = CopyResult{
				Success: false,
				Message: fmt.Sprintf("Failed to render and copy email: %v", err),
			}
		}

		resultJSON, _ := json.Marshal(result)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	copyTeamsMarkdownDesc, err := toolParamDescription(copyTeamsSpec, "markdown")
	if err != nil {
		return err
	}
	copyTeamsTool := mcp.NewTool(
		"copy_teams",
		mcp.WithDescription(copyTeamsSpec.Description),
		mcp.WithTitleAnnotation("Copy Teams-ready message"),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithString("markdown", mcp.Required(), mcp.Description(copyTeamsMarkdownDesc)),
	)
	s.AddTool(copyTeamsTool, func(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args CopyTeamsArgs
		argsBytes, err := json.Marshal(request.Params.Arguments)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Invalid arguments: %v", err)), nil
		}
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Invalid arguments: %v", err)), nil
		}
		if strings.TrimSpace(args.Markdown) == "" {
			return mcp.NewToolResultError("markdown is required"), nil
		}

		copyErr := clippy.CopyTeams(args.Markdown)
		result := CopyResult{
			Success: copyErr == nil,
			Type:    "rich_teams",
			Message: fmt.Sprintf("Copied %d characters as Teams-ready rich text; paste with Command-V (Teams rendering not verified)", utf8.RuneCountInString(args.Markdown)),
		}
		if copyErr != nil {
			result.Message = fmt.Sprintf("Failed to render and copy Teams message: %v", copyErr)
		}
		resultJSON, _ := json.Marshal(result)
		toolResult := mcp.NewToolResultText(string(resultJSON))
		toolResult.IsError = copyErr != nil
		return toolResult, nil
	})

	copySlackMarkdownDesc, err := toolParamDescription(copySlackSpec, "markdown")
	if err != nil {
		return err
	}
	copySlackPreviewDesc, err := toolParamDescription(copySlackSpec, "preview")
	if err != nil {
		return err
	}
	copySlackExpectedCodeBlocksDesc, err := toolParamDescription(copySlackSpec, "expected_code_blocks")
	if err != nil {
		return err
	}
	copySlackExpectedNativeTablesDesc, err := toolParamDescription(copySlackSpec, "expected_native_tables")
	if err != nil {
		return err
	}

	copySlackTool := mcp.NewTool(
		"copy_slack",
		mcp.WithDescription(copySlackSpec.Description),
		mcp.WithTitleAnnotation("Copy Slack-ready message"),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithString("markdown", mcp.Required(), mcp.Description(copySlackMarkdownDesc)),
		mcp.WithBoolean("preview", mcp.Description(copySlackPreviewDesc)),
		mcp.WithNumber("expected_code_blocks", mcp.Min(0), mcp.Description(copySlackExpectedCodeBlocksDesc), func(schema map[string]any) {
			schema["type"] = "integer"
		}),
		mcp.WithNumber("expected_native_tables", mcp.Min(0), mcp.Description(copySlackExpectedNativeTablesDesc), func(schema map[string]any) {
			schema["type"] = "integer"
		}),
	)

	// Add native Slack message handler. This writes the clipboard only; it
	// never posts or sends a message.
	s.AddTool(copySlackTool, handleCopySlack)

	// Define paste tool
	pasteDestDesc, err := toolParamDescription(pasteSpec, "destination")
	if err != nil {
		return err
	}

	pasteTool := mcp.NewTool(
		"clipboard_paste",
		mcp.WithDescription(pasteSpec.Description),
		mcp.WithString("destination", mcp.Description(pasteDestDesc)),
	)

	// Add paste tool handler
	s.AddTool(pasteTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args PasteArgs
		argsBytes, _ := json.Marshal(request.Params.Arguments)
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}

		// Default to current directory
		if args.Destination == "" {
			args.Destination = "."
		}

		// Try pasting to file
		pasteResult, err := clippy.PasteToFile(args.Destination)
		if err != nil {
			// If that fails, try getting text content
			text, hasText := clippy.GetText()
			if hasText {
				result := PasteResult{
					Success: true,
					Text:    text,
					Message: "Retrieved text from clipboard",
				}
				resultJSON, _ := json.Marshal(result)
				return &mcp.CallToolResult{
					Content: []mcp.Content{mcp.TextContent{
						Type: "text",
						Text: string(resultJSON),
					}},
				}, nil
			}

			result := PasteResult{
				Success: false,
				Message: fmt.Sprintf("Failed to paste: %v", err),
			}
			resultJSON, _ := json.Marshal(result)
			return &mcp.CallToolResult{
				Content: []mcp.Content{mcp.TextContent{
					Type: "text",
					Text: string(resultJSON),
				}},
			}, nil
		}

		// Build result based on what was pasted
		result := PasteResult{
			Success: true,
		}

		switch pasteResult.Type {
		case "files":
			result.Files = pasteResult.Files
			result.Message = fmt.Sprintf("Pasted %d file(s) to %s", len(pasteResult.Files), args.Destination)
		case "text":
			if len(pasteResult.Files) > 0 {
				result.Text = pasteResult.Files[0] // Text saved to file
				result.Message = fmt.Sprintf("Pasted text content to %s", pasteResult.Files[0])
			}
		}

		resultJSON, _ := json.Marshal(result)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	// Define recent downloads tool
	recentCountDesc, err := toolParamDescription(recentSpec, "count")
	if err != nil {
		return err
	}
	recentDurationDesc, err := toolParamDescription(recentSpec, "duration")
	if err != nil {
		return err
	}

	recentTool := mcp.NewTool(
		"get_recent_downloads",
		mcp.WithDescription(recentSpec.Description),
		mcp.WithNumber("count", mcp.Description(recentCountDesc)),
		mcp.WithString("duration", mcp.Description(recentDurationDesc)),
	)

	// Add recent downloads tool handler
	s.AddTool(recentTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args RecentDownloadsArgs
		argsBytes, _ := json.Marshal(request.Params.Arguments)
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}

		// Set defaults
		if args.Count == 0 {
			args.Count = 10
		}

		// Parse duration if provided
		config := recent.PickerConfig{}
		if args.Duration != "" {
			maxAge, err := recent.ParseDuration(args.Duration)
			if err != nil {
				return nil, fmt.Errorf("invalid duration: %w", err)
			}
			config.MaxAge = maxAge
		}

		// Get recent downloads
		files, err := recent.GetRecentDownloads(config, args.Count)
		if err != nil {
			return nil, fmt.Errorf("failed to get recent downloads: %w", err)
		}

		// Convert to response format
		var recentFiles []RecentFile
		for _, file := range files {
			recentFiles = append(recentFiles, RecentFile{
				Path:     file.Path,
				Name:     file.Name,
				Size:     file.Size,
				Modified: file.Modified.Format("2006-01-02 15:04:05"),
			})
		}

		resultJSON, _ := json.Marshal(recentFiles)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	// Define buffer_copy tool
	bufferCopyFileDesc, err := toolParamDescription(bufferCopySpec, "file")
	if err != nil {
		return err
	}
	bufferCopyStartDesc, err := toolParamDescription(bufferCopySpec, "start_line")
	if err != nil {
		return err
	}
	bufferCopyEndDesc, err := toolParamDescription(bufferCopySpec, "end_line")
	if err != nil {
		return err
	}

	bufferCopyTool := mcp.NewTool(
		"buffer_copy",
		mcp.WithDescription(bufferCopySpec.Description),
		mcp.WithString("file", mcp.Description(bufferCopyFileDesc), mcp.Required()),
		mcp.WithNumber("start_line", mcp.Description(bufferCopyStartDesc)),
		mcp.WithNumber("end_line", mcp.Description(bufferCopyEndDesc)),
	)

	// Add buffer_copy tool handler
	s.AddTool(bufferCopyTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args BufferCopyArgs
		argsBytes, _ := json.Marshal(request.Params.Arguments)
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}

		if args.File == "" {
			return nil, fmt.Errorf("file parameter is required")
		}

		absPath, err := filepath.Abs(args.File)
		if err != nil {
			return nil, fmt.Errorf("invalid file path: %w", err)
		}

		// Read the entire file
		content, err := os.ReadFile(absPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read file: %w", err)
		}

		lines := strings.Split(string(content), "\n")
		var rangeStr string
		var linesToCopy []string

		// Handle line range
		if args.StartLine > 0 || args.EndLine > 0 {
			start := args.StartLine
			end := args.EndLine

			if start < 1 {
				start = 1
			}
			if end < 1 || end > len(lines) {
				end = len(lines)
			}
			if start > end {
				return nil, fmt.Errorf("start_line (%d) cannot be greater than end_line (%d)", start, end)
			}

			linesToCopy = lines[start-1 : end]
			rangeStr = fmt.Sprintf("%d-%d", start, end)
		} else {
			linesToCopy = lines
			rangeStr = "all"
		}

		// Store raw bytes in buffer
		copiedContent := []byte(strings.Join(linesToCopy, "\n"))
		agentBuffer.Content = copiedContent
		agentBuffer.Lines = len(linesToCopy)
		agentBuffer.SourceFile = filepath.Base(absPath)
		agentBuffer.SourceRange = rangeStr

		result := BufferResult{
			Success:     true,
			Message:     fmt.Sprintf("Copied %d lines from %s (lines %s)", len(linesToCopy), filepath.Base(absPath), rangeStr),
			Lines:       len(linesToCopy),
			SourceFile:  filepath.Base(absPath),
			SourceRange: rangeStr,
		}

		resultJSON, _ := json.Marshal(result)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	// Define buffer_paste tool
	bufferPasteFileDesc, err := toolParamDescription(bufferPasteSpec, "file")
	if err != nil {
		return err
	}
	bufferPasteModeDesc, err := toolParamDescription(bufferPasteSpec, "mode")
	if err != nil {
		return err
	}
	bufferPasteAtDesc, err := toolParamDescription(bufferPasteSpec, "at_line")
	if err != nil {
		return err
	}
	bufferPasteToDesc, err := toolParamDescription(bufferPasteSpec, "to_line")
	if err != nil {
		return err
	}

	bufferPasteTool := mcp.NewTool(
		"buffer_paste",
		mcp.WithDescription(bufferPasteSpec.Description),
		mcp.WithString("file", mcp.Description(bufferPasteFileDesc), mcp.Required()),
		mcp.WithString("mode", mcp.Description(bufferPasteModeDesc)),
		mcp.WithNumber("at_line", mcp.Description(bufferPasteAtDesc)),
		mcp.WithNumber("to_line", mcp.Description(bufferPasteToDesc)),
	)

	// Add buffer_paste tool handler
	s.AddTool(bufferPasteTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args BufferPasteArgs
		argsBytes, _ := json.Marshal(request.Params.Arguments)
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}

		if len(agentBuffer.Content) == 0 {
			return nil, fmt.Errorf("buffer is empty - use buffer_copy first")
		}

		if args.File == "" {
			return nil, fmt.Errorf("file parameter is required")
		}

		absPath, err := filepath.Abs(args.File)
		if err != nil {
			return nil, fmt.Errorf("invalid file path: %w", err)
		}

		mode := args.Mode
		if mode == "" {
			mode = "append"
		}

		// Read target file if it exists
		var targetLines []string
		existingContent, err := os.ReadFile(absPath)
		if err != nil {
			if !os.IsNotExist(err) {
				return nil, fmt.Errorf("failed to read target file: %w", err)
			}
			// File doesn't exist, create it
			targetLines = []string{}
		} else {
			targetLines = strings.Split(string(existingContent), "\n")
		}

		bufferLines := strings.Split(string(agentBuffer.Content), "\n")
		var newLines []string

		switch mode {
		case "append":
			// Append buffer content to end of file
			newLines = append(targetLines, bufferLines...)

		case "insert":
			if args.AtLine < 1 {
				return nil, fmt.Errorf("at_line is required for insert mode")
			}
			insertAt := args.AtLine - 1
			if insertAt > len(targetLines) {
				insertAt = len(targetLines)
			}
			// Insert buffer content at specified line
			newLines = make([]string, 0, len(targetLines)+len(bufferLines))
			newLines = append(newLines, targetLines[:insertAt]...)
			newLines = append(newLines, bufferLines...)
			newLines = append(newLines, targetLines[insertAt:]...)

		case "replace":
			if args.AtLine < 1 || args.ToLine < 1 {
				return nil, fmt.Errorf("at_line and to_line are required for replace mode")
			}
			replaceFrom := args.AtLine - 1
			replaceTo := args.ToLine
			if replaceFrom >= len(targetLines) {
				return nil, fmt.Errorf("at_line %d is beyond file length %d", args.AtLine, len(targetLines))
			}
			if replaceTo > len(targetLines) {
				replaceTo = len(targetLines)
			}
			// Replace lines [from, to] with buffer content
			newLines = make([]string, 0)
			newLines = append(newLines, targetLines[:replaceFrom]...)
			newLines = append(newLines, bufferLines...)
			newLines = append(newLines, targetLines[replaceTo:]...)

		default:
			return nil, fmt.Errorf("invalid mode %q: must be 'append', 'insert', or 'replace'", mode)
		}

		// Write the new content
		newContent := []byte(strings.Join(newLines, "\n"))
		if err := os.WriteFile(absPath, newContent, 0644); err != nil {
			return nil, fmt.Errorf("failed to write file: %w", err)
		}

		result := BufferResult{
			Success:     true,
			Message:     fmt.Sprintf("Pasted %d lines to %s (mode: %s)", agentBuffer.Lines, filepath.Base(absPath), mode),
			Lines:       agentBuffer.Lines,
			SourceFile:  agentBuffer.SourceFile,
			SourceRange: agentBuffer.SourceRange,
		}

		resultJSON, _ := json.Marshal(result)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	// Define buffer_cut tool
	bufferCutFileDesc, err := toolParamDescription(bufferCutSpec, "file")
	if err != nil {
		return err
	}
	bufferCutStartDesc, err := toolParamDescription(bufferCutSpec, "start_line")
	if err != nil {
		return err
	}
	bufferCutEndDesc, err := toolParamDescription(bufferCutSpec, "end_line")
	if err != nil {
		return err
	}

	bufferCutTool := mcp.NewTool(
		"buffer_cut",
		mcp.WithDescription(bufferCutSpec.Description),
		mcp.WithString("file", mcp.Description(bufferCutFileDesc), mcp.Required()),
		mcp.WithNumber("start_line", mcp.Description(bufferCutStartDesc)),
		mcp.WithNumber("end_line", mcp.Description(bufferCutEndDesc)),
	)

	// Add buffer_cut tool handler
	s.AddTool(bufferCutTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args BufferCutArgs
		argsBytes, _ := json.Marshal(request.Params.Arguments)
		if err := json.Unmarshal(argsBytes, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}

		if args.File == "" {
			return nil, fmt.Errorf("file parameter is required")
		}

		absPath, err := filepath.Abs(args.File)
		if err != nil {
			return nil, fmt.Errorf("invalid file path: %w", err)
		}

		// Read the entire file
		content, err := os.ReadFile(absPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read file: %w", err)
		}

		lines := strings.Split(string(content), "\n")
		var rangeStr string
		var linesToCut []string
		var remainingLines []string

		// Handle line range
		if args.StartLine > 0 || args.EndLine > 0 {
			start := args.StartLine
			end := args.EndLine

			if start < 1 {
				start = 1
			}
			if end < 1 || end > len(lines) {
				end = len(lines)
			}
			if start > end {
				return nil, fmt.Errorf("start_line (%d) cannot be greater than end_line (%d)", start, end)
			}

			// Lines to cut
			linesToCut = lines[start-1 : end]

			// Remaining lines (everything except what we cut)
			remainingLines = append([]string{}, lines[:start-1]...)
			remainingLines = append(remainingLines, lines[end:]...)

			rangeStr = fmt.Sprintf("%d-%d", start, end)
		} else {
			// Cut entire file
			linesToCut = lines
			remainingLines = []string{}
			rangeStr = "all"
		}

		// Store cut content in buffer first (atomic - only delete if this succeeds)
		cutContent := []byte(strings.Join(linesToCut, "\n"))
		agentBuffer.Content = cutContent
		agentBuffer.Lines = len(linesToCut)
		agentBuffer.SourceFile = filepath.Base(absPath)
		agentBuffer.SourceRange = rangeStr

		// Now write back the file without the cut lines
		newContent := []byte(strings.Join(remainingLines, "\n"))
		if err := os.WriteFile(absPath, newContent, 0644); err != nil {
			return nil, fmt.Errorf("failed to write file after cut: %w", err)
		}

		result := BufferResult{
			Success:     true,
			Message:     fmt.Sprintf("Cut %d lines from %s (lines %s) to buffer and removed from file", len(linesToCut), filepath.Base(absPath), rangeStr),
			Lines:       len(linesToCut),
			SourceFile:  filepath.Base(absPath),
			SourceRange: rangeStr,
		}

		resultJSON, _ := json.Marshal(result)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	// Define buffer_list tool
	bufferListTool := mcp.NewTool(
		"buffer_list",
		mcp.WithDescription(bufferListSpec.Description),
	)

	// Add buffer_list tool handler
	s.AddTool(bufferListTool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if len(agentBuffer.Content) == 0 {
			result := BufferResult{
				Success: true,
				Message: "Buffer is empty",
			}
			resultJSON, _ := json.Marshal(result)
			return &mcp.CallToolResult{
				Content: []mcp.Content{mcp.TextContent{
					Type: "text",
					Text: string(resultJSON),
				}},
			}, nil
		}

		result := BufferResult{
			Success:     true,
			Message:     fmt.Sprintf("Buffer contains %d lines from %s (lines %s)", agentBuffer.Lines, agentBuffer.SourceFile, agentBuffer.SourceRange),
			Lines:       agentBuffer.Lines,
			SourceFile:  agentBuffer.SourceFile,
			SourceRange: agentBuffer.SourceRange,
		}

		resultJSON, _ := json.Marshal(result)
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.TextContent{
				Type: "text",
				Text: string(resultJSON),
			}},
		}, nil
	})

	// Add prompts for common operations
	copyPromptArg, err := promptArgSpec(copyPromptSpec, "count")
	if err != nil {
		return err
	}
	copyPromptArgOptions := []mcp.ArgumentOption{
		mcp.ArgumentDescription(copyPromptArg.Description),
	}
	if copyPromptArg.Required {
		copyPromptArgOptions = append(copyPromptArgOptions, mcp.RequiredArgument())
	}

	s.AddPrompt(mcp.NewPrompt(
		"copy-recent-download",
		mcp.WithPromptDescription(copyPromptSpec.Description),
		mcp.WithArgument("count", copyPromptArgOptions...),
	), func(ctx context.Context, request mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		count := "1"
		if val, ok := request.Params.Arguments["count"]; ok {
			count = fmt.Sprintf("%v", val)
		}

		return &mcp.GetPromptResult{
			Messages: []mcp.PromptMessage{
				{
					Role: mcp.RoleUser,
					Content: mcp.TextContent{
						Type: "text",
						Text: fmt.Sprintf("Copy my %s most recent download(s) to the clipboard.", count),
					},
				},
			},
		}, nil
	})

	s.AddPrompt(mcp.NewPrompt(
		"paste-here",
		mcp.WithPromptDescription(pastePromptSpec.Description),
	), func(ctx context.Context, request mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{
			Messages: []mcp.PromptMessage{
				{
					Role: mcp.RoleUser,
					Content: mcp.TextContent{
						Type: "text",
						Text: "Paste the clipboard content to the current directory.",
					},
				},
			},
		}, nil
	})

	// Start the server
	return server.ServeStdio(s)
}

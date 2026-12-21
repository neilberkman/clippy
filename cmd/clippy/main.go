package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/neilberkman/clippy"
	"github.com/neilberkman/clippy/cmd/clippy/mcp"
	"github.com/neilberkman/clippy/cmd/internal/common"
	"github.com/neilberkman/clippy/internal/log"
	"github.com/neilberkman/clippy/pkg/recent"
	"github.com/neilberkman/clippy/pkg/spotlight"
	"github.com/spf13/cobra"
)

var (
	verbose         bool
	debug           bool
	cleanup         = true
	tempDir         = ""
	recentFlag      string
	interactiveFlag string
	findFlag        string
	paste           bool
	absoluteTime    bool
	textMode        bool
	clearFlag       bool
	foldersFlag     []string
	defaultFolders  []string
	mimeType        string
	logger          *log.Logger
)

func main() {
	// Clippy only works on macOS
	if runtime.GOOS != "darwin" {
		fmt.Fprintf(os.Stderr, "Error: Clippy only works on macOS (detected: %s)\n", runtime.GOOS)
		fmt.Fprintln(os.Stderr, "Clippy uses macOS-specific clipboard APIs and frameworks.")
		os.Exit(1)
	}

	// Preprocess args to convert "-r 3" to "-r=3" for Cobra compatibility
	os.Args = preprocessArgs(os.Args)

	var rootCmd = &cobra.Command{
		Use:   "clippy [files...]",
		Short: "Smart clipboard tool for macOS",
		Args:  cobra.ArbitraryArgs,
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			return nil, cobra.ShellCompDirectiveDefault
		},
		Long: `clippy - Smart clipboard tool for macOS

Copy files from your terminal that actually paste into GUI apps. No more switching to Finder.

Examples:
  # Copy text from stdin
  echo "Hello, World!" | clippy

  # Copy a file as file reference (default for all files)
  clippy document.txt
  clippy image.png

  # Copy text file content instead of reference
  clippy -t document.txt
  clippy --text README.md

  # Copy multiple files at once
  clippy *.jpg
  clippy file1.pdf file2.doc file3.png

  # Copy from curl
  curl -s https://example.com/image.jpg | clippy

  # Copy most recent file(s) from Downloads/Desktop/Documents
  clippy -r            # copy the most recent file
  clippy -r 3          # copy the 3 most recent files
  clippy -r 5m         # copy all recent files from last 5 minutes
  clippy -r 1h         # copy all recent files from last hour

  # Limit search to specific folders
  clippy -r --folders downloads        # only search Downloads
  clippy -r --folders downloads,desktop # search Downloads and Desktop only

  # Interactive picker for recent files
  clippy -i            # show interactive picker with recent files
  clippy -i 3          # show picker with 3 most recent files
  clippy -i 5m         # show picker for files from last 5 minutes
  # Picker supports both single and multi-select:
  # - Space to toggle selection
  # - Enter to copy (selected items or current item)
  # - p to copy & paste (selected items or current item)

  # Search for files using Spotlight
  clippy -f invoice            # search for files matching "invoice"
  clippy -f screenshot         # search for screenshots
  clippy -f .pdf               # search for all PDF files (by extension)
  clippy -f report.xlsx        # search for "report.xlsx" (specific file)
  # Shows interactive picker with results

  # Copy and paste in one step
  clippy file.txt --paste      # copy to clipboard AND paste to current dir
  clippy -r --paste            # copy most recent file and paste here
  clippy -i --paste            # pick recent file interactively and paste here

  # Clear clipboard
  clippy --clear               # empty the clipboard
  echo -n | clippy             # also clears the clipboard

  # Content type detection (auto-detects JSON, HTML, XML)
  echo '{"key": "value"}' | clippy     # Recognized as JSON
  clippy -t page.html                  # Recognized as HTML
  clippy -t file.txt --mime text/html  # Override type when needed

  # Render Markdown for rich paste into Gmail and other email composers
  clippy md2rich                       # Read Markdown from clipboard, replace it with rich content

  # Render Markdown for rich paste into Microsoft Teams
  clippy md2teams notes.md             # Teams: complete HTML + RTF only, no plain text
  # Teams falls back to raw text when plain text is offered.
  # Plain-text-only apps (Terminal, editors) therefore paste nothing.

Configuration:
  Create ~/.clippy.conf with:
    verbose = true        # Always show verbose output
    cleanup = false       # Disable automatic temp file cleanup
    temp_dir = /path      # Custom directory for temporary files
    absolute_time = true  # Show absolute timestamps in picker (default: relative)
    default_folders = downloads,desktop,documents  # Default folders to search (defaults to all three)

MCP Server:
  Install clippy as an MCP server for Claude Code:
    claude mcp add --scope user clippy $(which clippy) mcp-server

  For more info: clippy mcp-server --help`,
		Version:                    fmt.Sprintf("%s (%s) built on %s", common.Version, common.Commit, common.Date),
		SuggestionsMinimumDistance: 2,
		Run: func(cmd *cobra.Command, args []string) {
			// Load config file
			loadConfig(cmd)

			// Initialize logger
			logger = common.SetupLogger(verbose, debug)

			// If files are provided as arguments, handle them (takes precedence)
			if len(args) > 0 {
				if len(args) == 1 {
					// An arg that matches no file but looks like a mistyped
					// subcommand gets a suggestion instead of "file not found"
					if _, err := os.Stat(args[0]); os.IsNotExist(err) {
						if suggestions := cmd.SuggestionsFor(args[0]); len(suggestions) > 0 {
							logger.Error("unknown command %q\n\nDid you mean this?\n\t%s", args[0], strings.Join(suggestions, "\n\t"))
						}
					}
					handleFileMode(args[0])
				} else {
					handleMultipleFiles(args)
				}
				// Run cleanup and return
				if cleanup {
					cleanupOldTempFiles()
				}
				return
			}

			// Handle -f flag (Spotlight search)
			if cmd.Flags().Changed("find") {
				handleFindMode(findFlag)
				// Run cleanup and return
				if cleanup {
					cleanupOldTempFiles()
				}
				return
			}

			// Handle -i flag (interactive mode)
			if cmd.Flags().Changed("interactive") {
				handleRecentMode(interactiveFlag, true)
				// Run cleanup and return
				if cleanup {
					cleanupOldTempFiles()
				}
				return
			}

			// Handle -r flag (immediate copy)
			if cmd.Flags().Changed("recent") {
				handleRecentMode(recentFlag, false)
				// Run cleanup and return
				if cleanup {
					cleanupOldTempFiles()
				}
				return
			}

			// Handle --clear flag
			if clearFlag {
				if err := clearClipboard(); err != nil {
					logger.Error("Failed to clear clipboard: %v", err)
					os.Exit(1)
				}
				logger.Verbose("✅ Clipboard cleared")
				// Run cleanup and return
				if cleanup {
					cleanupOldTempFiles()
				}
				return
			}

			// Default: handle stream mode (stdin)
			handleStreamMode()

			// Run cleanup after main operation completes
			if cleanup {
				cleanupOldTempFiles()
			}
		},
	}

	// Add flags
	common.AddCommonFlags(rootCmd, &verbose, &debug)

	// Recent flag with optional value
	rootCmd.PersistentFlags().StringVarP(&recentFlag, "recent", "r", "", "Copy most recent file(s) from Downloads, Desktop, and Documents (defaults to 1, or specify number/duration like 3, 5m, 1h)")
	rootCmd.PersistentFlags().Lookup("recent").NoOptDefVal = " " // Allow -r without value

	// Interactive flag with optional value
	rootCmd.PersistentFlags().StringVarP(&interactiveFlag, "interactive", "i", "", "Show interactive picker for recent files from Downloads, Desktop, and Documents (optional: number/duration like 3, 5m, 1h)")
	rootCmd.PersistentFlags().Lookup("interactive").NoOptDefVal = " " // Allow -i without value

	// Find flag for Spotlight search
	rootCmd.PersistentFlags().StringVarP(&findFlag, "find", "f", "", "Search for files using Spotlight (e.g., 'invoice', '.pdf', 'report.xlsx')")

	rootCmd.PersistentFlags().BoolVar(&paste, "paste", false, "Also paste copied files to current directory")
	rootCmd.PersistentFlags().BoolVar(&cleanup, "cleanup", true, "Enable automatic temp file cleanup")
	rootCmd.PersistentFlags().BoolVarP(&textMode, "text", "t", false, "Copy text files as content instead of file reference")
	rootCmd.PersistentFlags().BoolVar(&clearFlag, "clear", false, "Clear the clipboard")
	rootCmd.PersistentFlags().StringSliceVar(&foldersFlag, "folders", nil, "Specific folders to search (e.g., --folders downloads,desktop). Options: downloads, desktop, documents")
	rootCmd.PersistentFlags().StringVarP(&mimeType, "mime", "m", "", "Manually specify MIME type for clipboard (e.g., text/html, application/json, text/xml)")

	// Add MCP server subcommand
	var mcpExamplesPath string
	var mcpToolsPath string
	var mcpPromptsPath string
	var mcpStrictMetadata bool

	var mcpCmd = &cobra.Command{
		Use:   "mcp-server",
		Short: "Start MCP server for AI/LLM integration",
		Long: `Start a Model Context Protocol (MCP) server that exposes clippy's functionality to AI assistants.

The MCP server allows AI assistants like Claude to interact with your clipboard programmatically.

Available tools:
- clipboard_copy: Copy text or files to clipboard
- copy_email: Copy a Markdown email draft as Gmail-ready rich text
- copy_slack: Copy a Markdown message as a native Slack message
- copy_teams: Copy a Markdown message as Teams-ready HTML and RTF
- clipboard_paste: Paste clipboard content to files
- get_recent_downloads: List recently downloaded files

Example usage with Claude Desktop:
Add to ~/Library/Application Support/Claude/claude_desktop_config.json:
{
  "mcpServers": {
    "clippy": {
      "command": "clippy",
      "args": ["mcp-server"]
    }
  }
}`,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(os.Stderr, "Starting Clippy MCP server...")
			if err := mcp.StartServerWithOptions(mcp.ServerOptions{
				ExamplesPath:   mcpExamplesPath,
				ToolsPath:      mcpToolsPath,
				PromptsPath:    mcpPromptsPath,
				StrictMetadata: mcpStrictMetadata,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "MCP server error: %v\n", err)
				os.Exit(1)
			}
		},
	}

	mcpCmd.Flags().StringVar(&mcpExamplesPath, "examples", "", "Path to JSON file with MCP examples overrides")
	mcpCmd.Flags().StringVar(&mcpToolsPath, "tools", "", "Path to JSON file with MCP tool description overrides")
	mcpCmd.Flags().StringVar(&mcpPromptsPath, "prompts", "", "Path to JSON file with MCP prompt overrides")
	mcpCmd.Flags().BoolVar(&mcpStrictMetadata, "strict-metadata", false, "Require override files to provide descriptions for every tool/prompt/parameter")

	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(newMD2RichCommand())
	rootCmd.AddCommand(newMD2TeamsCommand())
	rootCmd.AddCommand(newMD2SlackCommand())

	// Execute the command
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// markdownInput resolves the Markdown to render: an explicit file argument, a
// piped stdin stream, or whatever is on the clipboard. One helper keeps every
// render command accepting the same three sources.
func markdownInput(args []string) (string, error) {
	if len(args) == 1 && args[0] != "-" {
		data, err := os.ReadFile(args[0])
		if err != nil {
			return "", fmt.Errorf("could not read %s: %w", args[0], err)
		}
		if strings.TrimSpace(string(data)) == "" {
			return "", fmt.Errorf("%s contains no Markdown", args[0])
		}
		return string(data), nil
	}

	stat, _ := os.Stdin.Stat()
	piped := (stat.Mode() & os.ModeCharDevice) == 0
	if (len(args) == 1 && args[0] == "-") || piped {
		var buf bytes.Buffer
		if _, err := io.Copy(&buf, os.Stdin); err != nil {
			return "", fmt.Errorf("could not read from stdin: %w", err)
		}
		if strings.TrimSpace(buf.String()) == "" {
			return "", fmt.Errorf("stdin contained no Markdown")
		}
		return buf.String(), nil
	}

	markdown, ok := clippy.GetText()
	if !ok || strings.TrimSpace(markdown) == "" {
		return "", fmt.Errorf("clipboard is empty or contains no text")
	}
	return markdown, nil
}

func newMD2RichCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "md2rich [file.md]",
		Short: "Render Markdown for rich email paste",
		Long: `Render Markdown and place it on the clipboard as a rich pasteboard item
containing HTML, RTF, and plain-text representations.

Reads the named file, piped stdin, or the current clipboard contents.

The HTML follows Gmail-style tight line spacing and includes Mimestream-like
inline and fenced code formatting. RTF and plain text remain available as
fallbacks for applications that do not accept HTML.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			markdown, err := markdownInput(args)
			if err != nil {
				return err
			}
			if err := clippy.CopyMarkdown(markdown); err != nil {
				return err
			}
			if verbose {
				fmt.Fprintln(os.Stderr, "✅ Rendered Markdown as rich text")
			}
			return nil
		},
	}
}

func newMD2TeamsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "md2teams [file.md]",
		Short: "Render Markdown for rich Microsoft Teams paste",
		Long: `Render Markdown as a full UTF-8 HTML document with an RTF fallback.

Reads the named file, piped stdin, or the current clipboard contents.

Teams on macOS renders a rich paste only when HTML is a complete document and
no plain text is offered. When plain text is offered, Teams falls back to it
and shows raw text. Clippy therefore writes only HTML and RTF — no plain text.
Successful copying does not verify Teams rendering.

Plain-text-only apps (Terminal, editors) therefore paste nothing. Re-running
md2teams on its own output finds no Markdown on the clipboard.

Use CommonMark/GFM syntax, including **bold** and ~~strikethrough~~.

Examples:
  clippy md2teams notes.md
  cat release-notes.md | clippy md2teams
  clippy md2teams            # renders Markdown already on the clipboard`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			markdown, err := markdownInput(args)
			if err != nil {
				return err
			}
			if err := clippy.CopyTeams(markdown); err != nil {
				return err
			}
			if verbose {
				fmt.Fprintln(os.Stderr, "✅ Rendered Markdown as Teams-ready rich text")
			}
			return nil
		},
	}
}

func newMD2SlackCommand() *cobra.Command {
	var preview bool
	var expectedCodeBlocks, expectedNativeTables int
	command := &cobra.Command{
		Use:   "md2slack [file.md]",
		Short: "Render Markdown for native Slack paste",
		Long: `Render Markdown and place it on the clipboard in Slack's own message format.

Reads the named file, piped stdin, or the current clipboard contents.

Pasting into a Slack composer produces native formatting — bold, italic,
strikethrough, inline code, code blocks with their language, headings,
dividers, bulleted and numbered lists, block quotes, links, and tables —
because the clipboard carries the same message format Slack itself writes
when you copy a message.

A # heading pastes as a large Slack heading, and ## through ###### as a
smaller one. A --- line pastes as a Slack divider. Name the
language after the opening fence (` + "```go" + `) and the code block keeps it.
Headings inside lists and quotes stay bold text.

A Markdown pipe table becomes a native Slack table. Every table outside lists
and quotes becomes one, as long as it has at most 100 rows and 20 columns and
the message's tables hold at most 10,000 characters of cell text in total.
Any other table becomes text rows separated by pipes, and a table_flattened
warning names the table, says why, and says what to change. Older Slack
composers attach a pasted table only when it is the whole message and paste
tables among other content as text rows (warning table_needs_inline_support);
there, copy each table as a separate message.

Use fenced code blocks for code, logs, and other monospace text, with each
fence on its own line; indentation inside a fence is preserved. Images become
links. Slack composers that read only the older Delta format get bold headings
and a ──── line for each divider. Applications that do not understand the
Slack format receive plain text. Use CommonMark/GFM syntax, including **bold**
and ~~strikethrough~~.

--preview prints the formatting counts and warnings without changing the
clipboard. --expected-native-tables and --expected-code-blocks fail without
copying when the rendered count differs. The copy_slack MCP tool uses the same
renderer and checks.

Examples:
  clippy md2slack notes.md
  cat release-notes.md | clippy md2slack
  clippy md2slack            # renders Markdown already on the clipboard
  clippy md2slack --preview notes.md
  clippy md2slack --expected-native-tables 2 report.md`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			markdown, err := markdownInput(args)
			if err != nil {
				return err
			}
			opts := clippy.SlackCopyOptions{Preview: preview}
			if cmd.Flags().Changed("expected-code-blocks") {
				opts.ExpectedCodeBlocks = &expectedCodeBlocks
			}
			if cmd.Flags().Changed("expected-native-tables") {
				opts.ExpectedNativeTables = &expectedNativeTables
			}
			report, err := clippy.CopySlackWithOptions(markdown, opts)
			out := cmd.ErrOrStderr()
			if preview {
				out = cmd.OutOrStdout()
			}
			printf := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
			if report != nil {
				if preview {
					printf("Preview only; clipboard unchanged.\n")
				}
				if preview || verbose {
					printf("Generated %d code blocks (%d lines, %d with a language), %d inline code spans, %d headings, %d dividers, %d tables (%d native); Slack paste not verified\n", report.Formatting.CodeBlocks, report.Formatting.CodeLines, report.Formatting.CodeLanguages, report.Formatting.InlineCodeSpans, report.Formatting.Headings, report.Formatting.Dividers, report.Formatting.Tables, report.Formatting.NativeTables)
				}
				for _, warning := range report.Warnings {
					printf("Warning [%s]: %s\n", warning.Code, warning.Message)
				}
			}
			if err != nil {
				return err
			}
			if verbose && !preview {
				printf("✅ Rendered Markdown as a Slack message\n")
			}
			return nil
		},
	}
	command.Flags().BoolVar(&preview, "preview", false, "Print formatting counts and warnings without changing the clipboard")
	command.Flags().IntVar(&expectedNativeTables, "expected-native-tables", 0, "Copy only if the message renders this many native Slack tables")
	command.Flags().IntVar(&expectedCodeBlocks, "expected-code-blocks", 0, "Copy only if the message renders this many code blocks")
	return command
}

// clearClipboard clears the clipboard (common function for DRY code)
func clearClipboard() error {
	return clippy.ClearClipboard()
}

// handleRecentMode handles the --recent flag
func handleRecentMode(timeStr string, interactiveMode bool) {
	// Use Core function to parse the argument
	count, maxAge, err := recent.ParseRecentArgument(timeStr)
	if err != nil {
		logger.Error("%v", err)
		os.Exit(1)
	}

	// Get recent files based on criteria
	config := recent.PickerConfig{
		MaxAge:       maxAge,
		AbsoluteTime: absoluteTime,
	}

	// Pass count to Core layer for proper limiting
	// If interactive mode, get more files for the picker to show
	maxFiles := count
	if interactiveMode && (count == 0 || count == 1) {
		maxFiles = 20 // Default for interactive picker when no specific count given
	}

	// Handle folder selection if specified
	var searchDirs []string
	if len(foldersFlag) > 0 {
		searchDirs = mapFoldersToDirectories(foldersFlag)
		if len(searchDirs) == 0 {
			logger.Error("Invalid folder selection. Use: downloads, desktop, documents")
			os.Exit(1)
		}
	} else if len(defaultFolders) > 0 {
		// Use config defaults if no command line folders specified
		searchDirs = mapFoldersToDirectories(defaultFolders)
		logger.Debug("Using default folders from config: %v", searchDirs)
	}

	files, err := getRecentDownloadsWithDirs(config, maxFiles, searchDirs)
	if err != nil {
		logger.Error("Failed to find recent files: %v", err)
		os.Exit(1)
	}

	if len(files) == 0 {
		logger.Error("No recent files found")
		os.Exit(1)
	}

	// If interactive mode is requested, show the picker
	if interactiveMode {
		logger.Debug("Showing bubble tea picker with %d files", len(files))

		// Create refresh function that re-scans directories
		refreshFunc := func() ([]recent.FileInfo, error) {
			return getRecentDownloadsWithDirs(config, maxFiles, searchDirs)
		}

		result, err := showBubbleTeaPickerWithResult(files, config.AbsoluteTime, refreshFunc, searchDirs)
		if err != nil {
			if err.Error() == "cancelled" {
				fmt.Println("Cancelled.")
				os.Exit(0)
			}
			logger.Error("No files selected: %v", err)
			os.Exit(1)
		}

		if len(result.Files) == 0 {
			logger.Error("No files selected")
			os.Exit(1)
		}

		// Override paste flag if user pressed 'p' in picker
		if result.PasteMode {
			paste = true
		}

		// Handle selected files
		if len(result.Files) == 1 {
			logger.Verbose("Selected: %s (modified %s ago)", result.Files[0].Path, result.Files[0].Age().Round(time.Second))
			handleFileMode(result.Files[0].Path)
		} else {
			logger.Verbose("Selected %d files:", len(result.Files))
			var paths []string
			for _, file := range result.Files {
				logger.Verbose("  - %s (modified %s ago)", file.Path, file.Age().Round(time.Second))
				paths = append(paths, file.Path)
			}
			handleMultipleFiles(paths)
		}
	} else {
		// Non-interactive mode: files are already limited by Core layer
		if len(files) == 1 {
			logger.Verbose("Copying most recent file: %s (modified %s ago)",
				files[0].Name, files[0].Age().Round(time.Second))
			handleFileMode(files[0].Path)
		} else {
			logger.Verbose("Copying %d most recent files:", len(files))
			var paths []string
			for _, file := range files {
				logger.Verbose("  - %s (modified %s ago)", file.Name, file.Age().Round(time.Second))
				paths = append(paths, file.Path)
			}
			handleMultipleFiles(paths)
		}
	}
}

func handleFindMode(query string) {
	logger.Debug("Searching for files matching: %s", query)

	// Core business logic: search with metadata
	// Spotlight doesn't have reliable sorting, so we get results and sort in Go
	// Limitation: for very broad queries (.pdf), might not get newest files
	results, err := spotlight.SearchWithMetadata(spotlight.SearchOptions{
		Query:      query,
		MaxResults: 1000, // Reasonable limit - sorted by date after fetch
	})

	if err != nil {
		logger.Error("Spotlight search failed: %v", err)
		os.Exit(1)
	}

	if len(results) == 0 {
		logger.Error("No files found matching '%s'", query)
		os.Exit(1)
	}

	logger.Debug("Found %d files", len(results))

	// Debug: show first few results with dates
	if debug && len(results) > 0 {
		logger.Debug("First 10 results (sorted by date, newest first):")
		limit := 10
		if len(results) < limit {
			limit = len(results)
		}
		for i := 0; i < limit; i++ {
			logger.Debug("  [%d] %s (%s)", i+1, results[i].Name, results[i].Modified.Format("2006-01-02 15:04:05"))
		}
	}

	// Convert spotlight.FileInfo to recent.FileInfo for picker compatibility
	var files []recent.FileInfo
	for _, r := range results {
		files = append(files, recent.FileInfo{
			Path:     r.Path,
			Name:     r.Name,
			Size:     r.Size,
			Modified: r.Modified,
			IsDir:    r.IsDir,
		})
	}

	// Show picker with results
	// Create refresh function that re-runs the spotlight search
	refreshFunc := func() ([]recent.FileInfo, error) {
		newResults, err := spotlight.SearchWithMetadata(spotlight.SearchOptions{
			Query:      query,
			MaxResults: 1000,
		})
		if err != nil {
			return files, err
		}
		var newFiles []recent.FileInfo
		for _, r := range newResults {
			newFiles = append(newFiles, recent.FileInfo{
				Path:     r.Path,
				Name:     r.Name,
				Size:     r.Size,
				Modified: r.Modified,
				IsDir:    r.IsDir,
			})
		}
		return newFiles, nil
	}

	// Spotlight doesn't watch specific directories, pass nil for watchDirs
	pickerResult, err := showBubbleTeaPickerWithResult(files, absoluteTime, refreshFunc, nil)
	if err != nil {
		logger.Error("Picker error: %v", err)
		os.Exit(1)
	}

	if len(pickerResult.Files) == 0 {
		logger.Error("No files selected")
		os.Exit(1)
	}

	// Override paste flag if user pressed 'p' in picker
	if pickerResult.PasteMode {
		paste = true
	}

	// Handle selected files
	if len(pickerResult.Files) == 1 {
		logger.Verbose("Selected: %s", pickerResult.Files[0].Path)
		handleFileMode(pickerResult.Files[0].Path)
	} else {
		logger.Verbose("Selected %d files:", len(pickerResult.Files))
		var paths []string
		for _, file := range pickerResult.Files {
			logger.Verbose("  - %s", file.Path)
			paths = append(paths, file.Path)
		}
		handleMultipleFiles(paths)
	}
}

// Load configuration from ~/.clippy.conf. Flags given explicitly on the
// command line take precedence over config file values.
func loadConfig(cmd *cobra.Command) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return
	}

	configPath := filepath.Join(homeDir, ".clippy.conf")
	file, err := os.Open(configPath)
	if err != nil {
		return // No config file is fine
	}
	defer func() {
		if err := file.Close(); err != nil && verbose {
			fmt.Fprintf(os.Stderr, "Warning: failed to close config file: %v\n", err)
		}
	}()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		switch key {
		case "verbose":
			if (value == "true" || value == "1") && !cmd.Flags().Changed("verbose") {
				verbose = true
			}
		case "cleanup":
			if (value == "false" || value == "0") && !cmd.Flags().Changed("cleanup") {
				cleanup = false
			}
		case "temp_dir":
			tempDir = value
		case "absolute_time":
			if value == "true" || value == "1" {
				absoluteTime = true
			}
		case "default_folders":
			defaultFolders = strings.Split(value, ",")
		}
	}
}

// Logic for when a filename is provided as an argument
func handleFileMode(filePath string) {
	logger.Debug("handleFileMode called with path: %s", filePath)

	// If mime type is specified, use it directly
	if mimeType != "" && textMode {
		logger.Debug("Using manual MIME type: %s", mimeType)
		// Core handles file I/O - interface just passes path and type
		err := clippy.CopyFileAsTextWithType(filePath, mimeType)
		if err != nil {
			logger.Error("Could not copy file with MIME type %s: %v", mimeType, err)
			os.Exit(1)
		}

		logger.Verbose("✅ Copied text content from '%s' as %s", filepath.Base(filePath), mimeType)
		logger.Debug("Manual MIME type: %s", mimeType)
	} else {
		// Use auto-detection as before
		logger.Debug("Calling clippy.CopyWithResultAndMode for: %s (textMode=%v)", filePath, textMode)
		result, err := clippy.CopyWithResultAndMode(filePath, textMode)
		if err != nil {
			logger.Error("Could not copy file %s: %v", filePath, err)
			os.Exit(1)
		}
		logger.Debug("clippy.CopyWithResultAndMode returned successfully")

		// Show user-friendly verbose output
		if result.AsText {
			logger.Verbose("✅ Copied text content from '%s'", filepath.Base(filePath))
		} else {
			logger.Verbose("✅ Copied file reference for '%s'", filepath.Base(filePath))
		}

		// Show technical details in debug mode
		logger.Debug("Detection method: %s, Type: %s, AsText: %v", result.Method, result.Type, result.AsText)
	}

	// Handle paste flag
	logger.Debug("Paste flag is: %v", paste)
	pasteFiles([]string{filePath})
}

// Handle multiple files at once
func handleMultipleFiles(paths []string) {
	logger.Debug("handleMultipleFiles called with %d paths", len(paths))
	for i, path := range paths {
		logger.Debug("  Path[%d]: %s", i, path)
	}

	// Use the library function for multiple file copying
	logger.Debug("Calling clippy.CopyMultiple")
	err := clippy.CopyMultiple(paths)
	if err != nil {
		logger.Error("Could not copy files: %v", err)
		os.Exit(1)
	}
	logger.Debug("clippy.CopyMultiple returned successfully")

	logger.Verbose("✅ Copied %d file references", len(paths))
	if verbose {
		for _, path := range paths {
			fmt.Printf("  - %s\n", filepath.Base(path))
		}
	}

	// Handle paste flag
	logger.Debug("Paste flag is: %v", paste)
	pasteFiles(paths)
}

// Logic for when data is piped via stdin
func handleStreamMode() {
	// Check if stdin has data
	stat, _ := os.Stdin.Stat()
	if (stat.Mode() & os.ModeCharDevice) == 0 {
		// stdin has data - read it
		var buf bytes.Buffer
		_, err := io.Copy(&buf, os.Stdin)
		if err != nil {
			logger.Error("Could not read from stdin: %v", err)
			os.Exit(1)
		}

		// Check if input is empty
		if buf.Len() == 0 {
			// Empty input - clear clipboard
			if err := clearClipboard(); err != nil {
				logger.Error("Failed to clear clipboard: %v", err)
				os.Exit(1)
			}
			logger.Verbose("✅ Clipboard cleared (empty input)")
		} else {
			// Non-empty input - copy to clipboard
			if mimeType != "" {
				// Manual MIME type specified
				logger.Debug("Using manual MIME type for stream: %s", mimeType)
				err := clippy.CopyTextWithType(buf.String(), mimeType)
				if err != nil {
					logger.Error("Could not copy with MIME type %s: %v", mimeType, err)
					os.Exit(1)
				}
				logger.Verbose("✅ Copied content from stream as %s", mimeType)
			} else {
				// Auto-detection
				err := clippy.CopyDataWithTempDir(&buf, tempDir)
				if err != nil {
					logger.Error("Could not copy from stdin: %v", err)
					os.Exit(1)
				}
				logger.Verbose("✅ Copied content from stream using smart detection")
			}
		}
	} else {
		// No stdin data and no arguments - show usage
		logger.Error("No input provided. Use --help for usage information.")
		os.Exit(1)
	}
}

// Clean up old temp files that are no longer in clipboard
func cleanupOldTempFiles() {
	// Use the library function for cleanup
	clippy.CleanupTempFiles(tempDir, verbose)
}

// pasteFiles handles pasting files to current directory if --paste flag is set
func pasteFiles(files []string) {
	if !paste {
		return
	}

	for _, file := range files {
		err := recent.CopyFileToDestination(file, ".")
		if err != nil {
			logger.Error("Failed to paste file %s: %v", filepath.Base(file), err)
			continue
		}
	}
	logger.Verbose("✅ Also pasted %d files to current directory", len(files))
}

// preprocessArgs converts "-r 3" to "-r=3" for better Cobra compatibility
func preprocessArgs(args []string) []string {
	result := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		// Check if this is -r or -i flag
		if (arg == "-r" || arg == "--recent" || arg == "-i" || arg == "--interactive") && i+1 < len(args) {
			// Check if next arg looks like a value (not another flag)
			nextArg := args[i+1]
			if !strings.HasPrefix(nextArg, "-") {
				// Combine into single arg with =
				result = append(result, arg+"="+nextArg)
				i++ // Skip next arg since we consumed it
				continue
			}
		}
		result = append(result, arg)
	}
	return result
}

// mapFoldersToDirectories converts folder names to actual directory paths
func mapFoldersToDirectories(folders []string) []string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil
	}

	var dirs []string
	for _, folder := range folders {
		switch strings.ToLower(strings.TrimSpace(folder)) {
		case "downloads", "download":
			dirs = append(dirs, filepath.Join(homeDir, "Downloads"))
		case "desktop":
			dirs = append(dirs, filepath.Join(homeDir, "Desktop"))
		case "documents", "docs":
			dirs = append(dirs, filepath.Join(homeDir, "Documents"))
		}
	}
	return dirs
}

// getRecentDownloadsWithDirs gets recent downloads with custom directory list
func getRecentDownloadsWithDirs(config recent.PickerConfig, maxFiles int, customDirs []string) ([]recent.FileInfo, error) {
	opts := recent.DefaultFindOptions()
	if config.MaxAge != 0 {
		opts.MaxAge = config.MaxAge
	}
	if maxFiles > 0 {
		opts.MaxCount = maxFiles
	} else {
		opts.MaxCount = 20 // Default to 20 if not specified
	}

	// Override directories if custom ones are provided
	if len(customDirs) > 0 {
		opts.Directories = customDirs
	}

	files, err := recent.FindRecentFiles(opts)
	if err != nil {
		return nil, err
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no recent files found")
	}

	return files, nil
}

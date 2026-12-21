package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/neilberkman/clippy/internal/testenv"
	"github.com/neilberkman/clippy/pkg/clipboard"
)

func TestMain(m *testing.M) {
	// Clippy only works on macOS
	if runtime.GOOS != "darwin" {
		panic("Clippy tests require macOS (detected: " + runtime.GOOS + ")")
	}

	// Build the binary for testing
	cmd := exec.Command("go", "build", "-o", "clippy_test", ".")
	if err := cmd.Run(); err != nil {
		panic("Failed to build test binary: " + err.Error())
	}

	restore := testenv.Isolate()

	// Run tests
	code := m.Run()

	// Cleanup
	restore()
	_ = os.Remove("clippy_test")

	os.Exit(code)
}

func TestFileMode(t *testing.T) {
	tests := []struct {
		name     string
		file     string
		args     []string
		wantText bool
	}{
		{"text file default", "../../test-files/sample.txt", []string{"--verbose"}, false},
		{"text file with -t flag", "../../test-files/sample.txt", []string{"--verbose", "-t"}, true},
		{"elixir file default", "../../test-files/code.exs", []string{"--verbose"}, false},
		{"elixir file with -t flag", "../../test-files/code.exs", []string{"--verbose", "-t"}, true},
		{"pdf file", "../../test-files/test.pdf", []string{"--verbose"}, false},
		{"png file", "../../test-files/minimal.png", []string{"--verbose"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append(tt.args, tt.file)
			cmd := exec.Command("./clippy_test", args...)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("clippy failed: %v\nOutput: %s", err, output)
			}

			outputStr := string(output)
			if tt.wantText {
				if !strings.Contains(outputStr, "Copied text content") {
					t.Errorf("Expected text content copy, got: %s", outputStr)
				}
			} else {
				if !strings.Contains(outputStr, "Copied file reference") {
					t.Errorf("Expected file reference copy, got: %s", outputStr)
				}
			}
		})
	}
}

func TestStreamMode(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantText  bool
		inputFile string // optional: pipe file content
	}{
		{"text stream", "Hello, World!", true, ""},
		{"text file piped", "", true, "../../test-files/sample.txt"},
		{"binary file piped", "", false, "../../test-files/test.pdf"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command("./clippy_test", "--verbose")

			var stdin bytes.Buffer
			if tt.inputFile != "" {
				content, err := os.ReadFile(tt.inputFile)
				if err != nil {
					t.Fatalf("Failed to read input file: %v", err)
				}
				stdin.Write(content)
			} else {
				stdin.WriteString(tt.input)
			}

			cmd.Stdin = &stdin
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("clippy failed: %v\nOutput: %s", err, output)
			}

			outputStr := string(output)
			if !strings.Contains(outputStr, "Copied content from stream using smart detection") {
				t.Errorf("Expected smart stream copy, got: %s", outputStr)
			}
		})
	}
}

func TestMD2RichCommand(t *testing.T) {
	markdown := "Hello **team**.\n\n```go\nfmt.Println(\"hi\")\n```"
	if err := clipboard.CopyText(markdown); err != nil {
		t.Fatalf("seed clipboard: %v", err)
	}

	cmd := exec.Command("./clippy_test", "--verbose", "md2rich")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("md2rich failed: %v\nOutput: %s", err, output)
	}
	if !strings.Contains(string(output), "Rendered Markdown as rich text") {
		t.Fatalf("unexpected md2rich output: %s", output)
	}

	for _, typeName := range []string{"public.rtf", "public.html", "public.utf8-plain-text"} {
		if _, ok := clipboard.GetClipboardDataForType(typeName); !ok {
			t.Errorf("md2rich clipboard is missing %s", typeName)
		}
	}
}

func TestMD2TeamsCommand(t *testing.T) {
	markdown := "Hello **team** — 世界 👋."
	markdownFile := filepath.Join(t.TempDir(), "message.md")
	if err := os.WriteFile(markdownFile, []byte(markdown), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"file", "stdin", "explicit stdin", "clipboard"} {
		t.Run(source, func(t *testing.T) {
			if err := clipboard.CopyText(markdown); err != nil {
				t.Fatal(err)
			}
			args := []string{"--verbose", "md2teams"}
			switch source {
			case "file":
				args = append(args, markdownFile)
			case "explicit stdin":
				args = append(args, "-")
			}
			cmd := exec.Command("./clippy_test", args...)
			switch source {
			case "stdin", "explicit stdin":
				cmd.Stdin = strings.NewReader(markdown)
			case "clipboard":
				stdin, err := os.Open("/dev/null")
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = stdin.Close() }()
				cmd.Stdin = stdin
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("md2teams failed: %v\n%s", err, &stderr)
			}
			if stdout.Len() != 0 || !strings.Contains(stderr.String(), "✅ Rendered Markdown as Teams-ready rich text") {
				t.Errorf("unexpected output: stdout=%q stderr=%q", &stdout, &stderr)
			}
			html, ok := clipboard.GetClipboardDataForType("public.html")
			if !ok || !strings.HasPrefix(string(html), `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>`) || !strings.Contains(string(html), "<b>team</b> — 世界 👋.") || !strings.HasSuffix(string(html), "</body></html>") {
				t.Errorf("missing Teams document: %s", html)
			}
			rtf, ok := clipboard.GetClipboardDataForType("public.rtf")
			if !ok || !bytes.HasPrefix(rtf, []byte("{\\rtf")) {
				t.Errorf("missing RTF: %q", rtf)
			}
			if text, ok := clipboard.GetText(); ok && strings.TrimSpace(text) != "Hello team — 世界 👋." {
				t.Errorf("plain text = %q; want only RTF-derived text", text)
			}
		})
	}
}

func TestMD2SlackCommand(t *testing.T) {
	// Seed the clipboard with something unrelated so a passing assertion can
	// only come from the command having written the Slack payload itself.
	if err := clipboard.CopyText("placeholder"); err != nil {
		t.Fatalf("seed clipboard: %v", err)
	}

	markdownFile := filepath.Join(t.TempDir(), "message.md")
	if err := os.WriteFile(markdownFile, []byte("Ship **it**.\n\n- one\n- two\n"), 0o600); err != nil {
		t.Fatalf("write markdown file: %v", err)
	}

	cmd := exec.Command("./clippy_test", "--verbose", "md2slack", markdownFile)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("md2slack failed: %v\nOutput: %s", err, output)
	}
	if !strings.Contains(string(output), "Rendered Markdown as a Slack message") {
		t.Fatalf("unexpected md2slack output: %s", output)
	}

	for _, typeName := range []string{clipboard.ChromiumWebCustomDataType, "public.utf8-plain-text"} {
		if _, ok := clipboard.GetClipboardDataForType(typeName); !ok {
			t.Errorf("md2slack clipboard is missing %s", typeName)
		}
	}

	// The custom blob must carry the Slack delta, not just any bytes.
	data, ok := clipboard.GetClipboardDataForType(clipboard.ChromiumWebCustomDataType)
	if !ok {
		t.Fatal("no web custom data on clipboard")
	}
	if !strings.Contains(string(data), "s\x00l\x00a\x00c\x00k\x00") {
		t.Error("web custom data does not contain the slack MIME type (UTF-16)")
	}
}

func TestMD2SlackPreviewAndChecks(t *testing.T) {
	markdownFile := filepath.Join(t.TempDir(), "tables.md")
	markdown := "| a | b |\n|---|---|\n| 1 | 2 |\n\n- item\n\n  | c |\n  |---|\n  | 3 |\n\n| d |\n|---|\n| 4 |\n"
	if err := os.WriteFile(markdownFile, []byte(markdown), 0o600); err != nil {
		t.Fatal(err)
	}
	flattened := "Warning [table_flattened]: Table 2 of 3 became text rows separated by pipes: it is inside a list"

	for _, tc := range []struct {
		name       string
		args       []string
		wantErr    bool
		wantStdout []string
		wantStderr []string
	}{
		{"preview", []string{"--preview"}, false, []string{"Preview only; clipboard unchanged.", "Generated 0 code blocks (0 lines, 0 with a language), 0 inline code spans, 0 headings, 0 dividers, 3 tables (2 native)", flattened, "Warning [table_needs_inline_support]: Tables 1 and 3"}, nil},
		{"preview with a passing check", []string{"--preview", "--expected-native-tables", "2", "--expected-code-blocks", "0"}, false, []string{"3 tables (2 native)"}, nil},
		{"failing check", []string{"--expected-native-tables", "3"}, true, nil, []string{flattened, "Error: expected 3 native tables, rendered 2; clipboard unchanged."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := clipboard.CopyText("placeholder"); err != nil {
				t.Fatalf("seed clipboard: %v", err)
			}
			cmd := exec.Command("./clippy_test", append(append([]string{"md2slack"}, tc.args...), markdownFile)...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error = %v\nstdout: %s\nstderr: %s", err, tc.wantErr, stdout.String(), stderr.String())
			}
			for _, want := range tc.wantStdout {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("stdout lacks %q:\n%s", want, stdout.String())
				}
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr lacks %q:\n%s", want, stderr.String())
				}
			}
			if strings.Contains(stderr.String(), "Usage:") || strings.Count(stderr.String(), "Error:") > 1 {
				t.Errorf("error output repeats itself or prints usage:\n%s", stderr.String())
			}
			if text, _ := clipboard.GetText(); text != "placeholder" {
				t.Errorf("clipboard changed to %q", text)
			}
		})
	}
}

func TestMultipleFiles(t *testing.T) {
	t.Run("copy multiple files", func(t *testing.T) {
		cmd := exec.Command("./clippy_test", "--verbose", "../../test-files/minimal.png", "../../test-files/sample.txt")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("clippy failed: %v\nOutput: %s", err, output)
		}

		outputStr := string(output)
		if !strings.Contains(outputStr, "Copied 2 file references") {
			t.Errorf("Expected multiple file copy message, got: %s", outputStr)
		}

		if !strings.Contains(outputStr, "minimal.png") || !strings.Contains(outputStr, "sample.txt") {
			t.Errorf("Expected both file names in output, got: %s", outputStr)
		}

		files := clipboard.GetFiles()
		if len(files) != 2 || filepath.Base(files[0]) != "minimal.png" || filepath.Base(files[1]) != "sample.txt" {
			t.Errorf("expected both file references on clipboard, got %q", files)
		}
	})
}

// The file references used to be gone once clippy had exited in about 2% of
// copies on macOS 15, so a single copy would rarely show them going missing.
func TestCopiedFilesOutliveClippy(t *testing.T) {
	for _, names := range [][]string{{"test.pdf"}, {"minimal.png", "sample.txt"}} {
		args := make([]string, len(names))
		for i, name := range names {
			args[i] = "../../test-files/" + name
		}
		for attempt := 1; attempt <= 25; attempt++ {
			if output, err := exec.Command("./clippy_test", args...).CombinedOutput(); err != nil {
				t.Fatalf("clippy failed: %v\nOutput: %s", err, output)
			}
			files := clipboard.GetFiles()
			for i := range files {
				files[i] = filepath.Base(files[i])
			}
			if !slices.Equal(files, names) {
				text, _ := clipboard.GetText()
				t.Fatalf("copy %d of %q left file references %q and text %q on the clipboard", attempt, names, files, text)
			}
		}
	}
}

func TestFlags(t *testing.T) {
	t.Run("silent by default", func(t *testing.T) {
		// Create a temporary config file that sets verbose=false
		homeDir, _ := os.UserHomeDir()
		configPath := filepath.Join(homeDir, ".clippy.conf")

		// Backup existing config if it exists
		var backupData []byte
		hasBackup := false
		if data, err := os.ReadFile(configPath); err == nil {
			backupData = data
			hasBackup = true
		}

		// Write temporary config
		configContent := `verbose = false`
		if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		defer func() {
			if hasBackup {
				_ = os.WriteFile(configPath, backupData, 0644)
			} else {
				_ = os.Remove(configPath)
			}
		}()

		cmd := exec.Command("./clippy_test", "../../test-files/sample.txt")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("clippy failed: %v", err)
		}

		if len(output) > 0 {
			t.Errorf("Expected no output in silent mode, got: %s", output)
		}
	})

	t.Run("verbose flag", func(t *testing.T) {
		cmd := exec.Command("./clippy_test", "--verbose", "../../test-files/sample.txt")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("clippy failed: %v", err)
		}

		if !strings.Contains(string(output), "✅") {
			t.Errorf("Expected verbose output, got: %s", output)
		}
	})

}

func TestPipelines(t *testing.T) {
	tests := []struct {
		name       string
		pipeline   string
		wantOutput string
		wantError  bool
	}{
		{
			name:       "echo text to clippy",
			pipeline:   `echo "Hello from pipeline" | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
		{
			name:       "cat text file to clippy",
			pipeline:   `cat ../../test-files/sample.txt | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
		{
			name:       "cat binary file to clippy",
			pipeline:   `cat ../../test-files/test.pdf | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
		{
			name:       "find and xargs single file",
			pipeline:   `find ../../test-files -name "sample.txt" | xargs ./clippy_test -v`,
			wantOutput: "Copied file reference",
		},
		{
			name:       "find and xargs multiple files",
			pipeline:   `find ../../test-files \( -name "*.png" -o -name "*.pdf" \) -print0 | xargs -0 ./clippy_test -v`,
			wantOutput: "Copied", // Don't hardcode count - test files may change
		},
		{
			name:       "curl to clippy (simulated)",
			pipeline:   `echo -n "GIF89a" | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
		{
			name:       "empty input",
			pipeline:   `echo -n "" | ./clippy_test -v`,
			wantOutput: "Clipboard cleared",
			wantError:  false,
		},
		{
			name:       "multiline text",
			pipeline:   `printf "line1\nline2\nline3" | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
		{
			name:       "command output pipe",
			pipeline:   `ls -la ../../test-files | head -3 | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
		{
			name:       "base64 encoded binary",
			pipeline:   `base64 -i ../../test-files/minimal.png | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
		{
			name:       "json data",
			pipeline:   `echo '{"test": "data"}' | ./clippy_test -v`,
			wantOutput: "Copied content from stream using smart detection",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", tt.pipeline)
			output, err := cmd.CombinedOutput()

			if tt.wantError && err == nil {
				t.Errorf("Expected error but got none")
			}
			if !tt.wantError && err != nil {
				t.Errorf("Unexpected error: %v\nOutput: %s", err, output)
			}

			if tt.wantOutput != "" && !strings.Contains(string(output), tt.wantOutput) {
				t.Errorf("Expected output to contain %q, got: %s", tt.wantOutput, output)
			}
		})
	}
}

func TestConfigFile(t *testing.T) {
	// Create a temporary config file
	homeDir, _ := os.UserHomeDir()
	configPath := filepath.Join(homeDir, ".clippy.conf")

	// Backup existing config if it exists
	var backupData []byte
	if data, err := os.ReadFile(configPath); err == nil {
		backupData = data
		defer func() {
			_ = os.WriteFile(configPath, backupData, 0644)
		}()
	}

	// Test verbose config
	configContent := `# Test config
verbose = true
`
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}

	cmd := exec.Command("./clippy_test", "../../test-files/sample.txt")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("clippy failed with config: %v", err)
	}

	if !strings.Contains(string(output), "✅") {
		t.Errorf("Config file verbose=true not working, got: %s", output)
	}

	// Cleanup
	_ = os.Remove(configPath)
}

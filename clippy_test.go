package clippy

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gabriel-vasile/mimetype"
	"github.com/neilberkman/clippy/pkg/clipboard"
	"github.com/neilberkman/clippy/pkg/transform"
)

func TestIsTextualMimeType(t *testing.T) {
	tests := []struct {
		name     string
		mimeType string
		want     bool
	}{
		// Text types
		{"plain text", "text/plain", true},
		{"HTML", "text/html", true},
		{"CSS", "text/css", true},
		{"JavaScript text", "text/javascript", true},
		{"XML text", "text/xml", true},
		{"CSV text", "text/csv", true},

		// Application types that are actually text
		{"JSON", "application/json", true},
		{"XML app", "application/xml", true},
		{"JavaScript app", "application/javascript", true},
		{"YAML", "application/x-yaml", true},
		{"SQL", "application/sql", true},
		{"GraphQL", "application/graphql", true},
		{"XHTML", "application/xhtml+xml", true},
		{"JSON-LD", "application/ld+json", true},
		{"Atom feed", "application/atom+xml", true},
		{"RSS", "application/rss+xml", true},

		// Binary types (should return false)
		{"PDF", "application/pdf", false},
		{"ZIP", "application/zip", false},
		{"JPEG", "image/jpeg", false},
		{"PNG", "image/png", false},
		{"MP3", "audio/mpeg", false},
		{"MP4", "video/mp4", false},
		{"Binary", "application/octet-stream", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTextualMimeType(tt.mimeType); got != tt.want {
				t.Errorf("isTextualMimeType(%q) = %v, want %v", tt.mimeType, got, tt.want)
			}
		})
	}
}

func TestMimeToUTI(t *testing.T) {
	tests := []struct {
		name string
		mime string
		want string
	}{
		{"HTML", "text/html", "public.html"},
		{"JSON", "application/json", "public.json"},
		{"XML text", "text/xml", "public.xml"},
		{"XML app", "application/xml", "public.xml"},
		{"Plain text", "text/plain", "public.plain-text"},
		{"RTF text", "text/rtf", "public.rtf"},
		{"RTF app", "application/rtf", "public.rtf"},
		{"Markdown", "text/markdown", "net.daringfireball.markdown"},
		{"Unknown type", "application/unknown", "application/unknown"}, // Returns as-is
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mimeToUTI(tt.mime); got != tt.want {
				t.Errorf("mimeToUTI(%q) = %v, want %v", tt.mime, got, tt.want)
			}
		})
	}
}

func TestCopyTextWithAutoDetection(t *testing.T) {
	// Note: These tests check the detection logic but can't test actual clipboard operations
	// without mocking the clipboard package

	tests := []struct {
		name        string
		content     string
		wantUTI     string // Expected UTI that would be set
		description string
	}{
		{
			name:        "JSON content",
			content:     `{"key": "value", "number": 123}`,
			wantUTI:     "public.json",
			description: "Should detect JSON and set public.json",
		},
		{
			name:        "HTML content",
			content:     `<!DOCTYPE html><html><body><h1>Test</h1></body></html>`,
			wantUTI:     "public.html",
			description: "Should detect HTML and set public.html",
		},
		{
			name:        "XML content",
			content:     `<?xml version="1.0"?><root><item>test</item></root>`,
			wantUTI:     "public.xml",
			description: "Should detect XML and set public.xml",
		},
		{
			name:        "Plain text",
			content:     "This is just plain text without any special format.",
			wantUTI:     "", // Would use default CopyText
			description: "Should fall back to plain text",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Detect MIME type as the function would
			mtype := mimetype.Detect([]byte(tt.content))
			mimeStr := mtype.String()

			// Check what UTI would be selected
			var expectedUTI string
			switch {
			case strings.HasPrefix(mimeStr, "text/html"):
				expectedUTI = "public.html"
			case mimeStr == "application/json":
				expectedUTI = "public.json"
			case strings.HasPrefix(mimeStr, "text/xml") || mimeStr == "application/xml":
				expectedUTI = "public.xml"
			default:
				expectedUTI = ""
			}

			if expectedUTI != tt.wantUTI {
				t.Errorf("Content detection failed for %s\nDetected MIME: %s\nExpected UTI: %s\nGot UTI: %s",
					tt.name, mimeStr, tt.wantUTI, expectedUTI)
			}
		})
	}
}

func TestCopyTextWithType(t *testing.T) {
	// Test MIME to UTI conversion in CopyTextWithType
	tests := []struct {
		name           string
		typeIdentifier string
		wantUTI        string
	}{
		{"MIME type HTML", "text/html", "public.html"},
		{"MIME type JSON", "application/json", "public.json"},
		{"Direct UTI", "public.xml", "public.xml"},
		{"Unknown MIME", "application/custom", "application/custom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Check conversion logic
			result := tt.typeIdentifier
			if strings.Contains(result, "/") {
				result = mimeToUTI(result)
			}

			if result != tt.wantUTI {
				t.Errorf("Type conversion failed\nInput: %s\nExpected: %s\nGot: %s",
					tt.typeIdentifier, tt.wantUTI, result)
			}
		})
	}
}

func TestCopyMarkdownWritesRichRepresentations(t *testing.T) {
	markdown := "Hello **team**.\n\n```go\nfmt.Println(\"hi\")\n```"
	if err := CopyMarkdown(markdown); err != nil {
		t.Fatalf("CopyMarkdown() error = %v", err)
	}

	htmlData, ok := clipboard.GetClipboardDataForType("public.html")
	if !ok {
		t.Fatal("CopyMarkdown() did not write public.html")
	}
	html := string(htmlData)
	for _, want := range []string{"<b>team</b>", "<pre", "fmt.Println"} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML missing %q: %s", want, html)
		}
	}

	rtf, ok := clipboard.GetClipboardDataForType("public.rtf")
	if !ok || !strings.HasPrefix(string(rtf), "{\\rtf") {
		t.Errorf("CopyMarkdown() did not write valid RTF; present=%v prefix=%q", ok, string(rtf[:min(len(rtf), 12)]))
	}

	plain, ok := clipboard.GetText()
	if !ok || !strings.Contains(plain, "fmt.Println") {
		t.Errorf("CopyMarkdown() plain fallback = %q, present=%v", plain, ok)
	}
}

func TestCopyTeamsWritesDocumentAndRTF(t *testing.T) {
	markdown := "**naïve café — 世界 👋**"
	rich, err := transform.MarkdownToRichText(markdown)
	if err != nil {
		t.Fatal(err)
	}
	if err := clipboard.CopyText("stale text"); err != nil {
		t.Fatal(err)
	}
	if err := CopyTeams(markdown); err != nil {
		t.Fatal(err)
	}
	wantHTML := `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>` + rich.HTML + `</body></html>`
	for _, tc := range []struct {
		typeName string
		want     []byte
	}{
		{"public.html", []byte(wantHTML)},
		{"public.rtf", rich.RTF},
	} {
		got, ok := clipboard.GetClipboardDataForType(tc.typeName)
		if !ok || !bytes.Equal(got, tc.want) {
			t.Errorf("%s = %q (present=%v), want %q", tc.typeName, got, ok, tc.want)
		}
	}
	if text, ok := clipboard.GetText(); ok && strings.TrimSpace(text) != "naïve café — 世界 👋" {
		t.Errorf("plain text = %q; want only RTF-derived text, not Markdown or HTML source", text)
	}
}

func TestCopyTeamsRejectsEmptyMarkdownWithoutChangingClipboard(t *testing.T) {
	for _, markdown := range []string{"", " \t\r\n", "\u2003"} {
		if err := clipboard.CopyText("keep this"); err != nil {
			t.Fatal(err)
		}
		if err := CopyTeams(markdown); err == nil {
			t.Errorf("CopyTeams(%q) should fail", markdown)
		}
		if text, ok := clipboard.GetText(); !ok || text != "keep this" {
			t.Errorf("CopyTeams(%q) changed clipboard: %q, %v", markdown, text, ok)
		}
		if _, ok := clipboard.GetClipboardDataForType("public.html"); ok {
			t.Error("empty input added HTML to clipboard")
		}
	}
}

func TestCopyEmailUsesExplicitRegions(t *testing.T) {
	if err := CopyEmail("Bonjour,", "Voici le problème.\n\n**Détails** ci-dessous.", "Cordialement,\nNeil"); err != nil {
		t.Fatalf("CopyEmail() error = %v", err)
	}

	htmlData, ok := clipboard.GetClipboardDataForType("public.html")
	if !ok {
		t.Fatal("CopyEmail() did not write public.html")
	}
	html := string(htmlData)
	if !strings.Contains(html, `<div>Bonjour,</div><div>Voici le problème.`) {
		t.Fatalf("salutation was not kept tight: %s", html)
	}
	if !strings.Contains(html, `<div>Cordialement,<br>Neil</div>`) {
		t.Fatalf("signoff line break was not preserved: %s", html)
	}

	plain, ok := clipboard.GetText()
	if !ok {
		t.Fatal("CopyEmail() did not write plain text")
	}
	if got, want := plain, "Bonjour,\nVoici le problème.\n\nDétails ci-dessous.\n\nCordialement,\nNeil"; got != want {
		t.Fatalf("plain text mismatch:\n got: %q\nwant: %q", got, want)
	}
}

func TestConvertImageFormat(t *testing.T) {
	// Verify the function handles errors gracefully
	_, err := convertImageFormat([]byte("not an image"), ".png")
	if err == nil {
		t.Error("Expected error for invalid image data")
	}

	// Test unsupported format
	_, err = convertImageFormat([]byte("fake image"), ".bmp")
	if err == nil {
		t.Error("Expected error for unsupported format")
	}
}

func TestCleanupTempFilesPreservesCopiedFiles(t *testing.T) {
	tempDir := t.TempDir()
	activePaths := []string{
		filepath.Join(tempDir, "clippy-active one.txt"),
		filepath.Join(tempDir, "clippy-active #2.txt"),
	}
	stalePath := filepath.Join(tempDir, "clippy-stale.txt")
	oldTime := time.Now().Add(-10 * time.Minute)
	for _, path := range append(activePaths, stalePath) {
		if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}

	if err := CopyMultiple(activePaths); err != nil {
		t.Fatal(err)
	}
	CleanupTempFiles(tempDir, false)
	for _, path := range activePaths {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("cleanup removed a copied file: %v", err)
		}
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Errorf("expected stale file to be removed, got %v", err)
	}

	if err := ClearClipboard(); err != nil {
		t.Fatal(err)
	}
	CleanupTempFiles(tempDir, false)
	for _, path := range activePaths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("expected cleared file %q to be removed, got %v", path, err)
		}
	}
}

func TestFindAvailableFilename(t *testing.T) {
	tmpDir := t.TempDir()

	tests := []struct {
		name          string
		existingFiles []string
		inputPath     string
		want          string
	}{
		{
			name:          "no conflict",
			existingFiles: []string{},
			inputPath:     tmpDir + "/photo.png",
			want:          tmpDir + "/photo.png",
		},
		{
			name:          "one conflict with extension",
			existingFiles: []string{"photo.png"},
			inputPath:     tmpDir + "/photo.png",
			want:          tmpDir + "/photo 2.png",
		},
		{
			name:          "two conflicts with extension",
			existingFiles: []string{"photo.png", "photo 2.png"},
			inputPath:     tmpDir + "/photo.png",
			want:          tmpDir + "/photo 3.png",
		},
		{
			name:          "no conflict without extension",
			existingFiles: []string{},
			inputPath:     tmpDir + "/README",
			want:          tmpDir + "/README",
		},
		{
			name:          "one conflict without extension",
			existingFiles: []string{"README"},
			inputPath:     tmpDir + "/README",
			want:          tmpDir + "/README 2",
		},
		{
			name:          "multiple conflicts without extension",
			existingFiles: []string{"README", "README 2", "README 3"},
			inputPath:     tmpDir + "/README",
			want:          tmpDir + "/README 4",
		},
		{
			name:          "multi-part extension",
			existingFiles: []string{"archive.tar.gz"},
			inputPath:     tmpDir + "/archive.tar.gz",
			want:          tmpDir + "/archive 2.tar.gz",
		},
		{
			name:          "multi-part extension multiple conflicts",
			existingFiles: []string{"backup.tar.bz2", "backup 2.tar.bz2"},
			inputPath:     tmpDir + "/backup.tar.bz2",
			want:          tmpDir + "/backup 3.tar.bz2",
		},
		{
			name:          "gaps in numbering",
			existingFiles: []string{"file.txt", "file 3.txt"},
			inputPath:     tmpDir + "/file.txt",
			want:          tmpDir + "/file 2.txt",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, f := range tt.existingFiles {
				if err := os.WriteFile(tmpDir+"/"+f, []byte("test"), 0644); err != nil {
					t.Fatalf("Failed to create test file: %v", err)
				}
			}

			got := findAvailableFilename(tt.inputPath, false)
			if got != tt.want {
				t.Errorf("findAvailableFilename(%q, false)\n  got:  %q\n  want: %q", tt.inputPath, got, tt.want)
			}

			for _, f := range tt.existingFiles {
				_ = os.Remove(tmpDir + "/" + f)
			}
		})
	}
}

func TestFindAvailableFilenameWithForce(t *testing.T) {
	tmpDir := t.TempDir()

	if err := os.WriteFile(tmpDir+"/existing.txt", []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	path := tmpDir + "/existing.txt"
	got := findAvailableFilename(path, true)
	want := path

	if got != want {
		t.Errorf("findAvailableFilename(%q, true) should return original path when force=true\n  got:  %q\n  want: %q", path, got, want)
	}
}

func TestCopyFilesToDestination_Directory(t *testing.T) {
	srcRoot := t.TempDir()
	srcDir := srcRoot + "/src-folder"
	if err := os.MkdirAll(srcDir+"/nested", 0755); err != nil {
		t.Fatalf("Failed to create source dir: %v", err)
	}
	if err := os.WriteFile(srcDir+"/nested/file.txt", []byte("hello"), 0644); err != nil {
		t.Fatalf("Failed to create source file: %v", err)
	}

	destRoot := t.TempDir()

	// Destination is an existing directory: should copy folder into it.
	if _, err := copyFilesToDestination([]string{srcDir}, destRoot, false); err != nil {
		t.Fatalf("copyFilesToDestination returned error: %v", err)
	}

	got, err := os.ReadFile(destRoot + "/src-folder/nested/file.txt")
	if err != nil {
		t.Fatalf("Expected copied file, got error: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("Copied file content mismatch: got %q want %q", string(got), "hello")
	}
}

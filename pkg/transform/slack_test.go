package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

// decodeOps unpacks the delta document so tests can assert on operations
// rather than on JSON text.
func decodeOps(t *testing.T, delta string) []slackOp {
	t.Helper()
	var doc struct {
		Ops []slackOp `json:"ops"`
	}
	if err := json.Unmarshal([]byte(delta), &doc); err != nil {
		t.Fatalf("delta is not valid JSON: %v", err)
	}
	return doc.Ops
}

func renderSlack(t *testing.T, markdown string) []slackOp {
	t.Helper()
	message, err := MarkdownToSlack(markdown)
	if err != nil {
		t.Fatalf("MarkdownToSlack() error = %v", err)
	}
	return decodeOps(t, message.Delta)
}

// findInsert returns the operation inserting the given text.
func findInsert(ops []slackOp, text string) (slackOp, bool) {
	for _, op := range ops {
		if op.Insert == text {
			return op, true
		}
	}
	return slackOp{}, false
}

// attrOf reports one attribute of the operation inserting text.
func attrOf(t *testing.T, ops []slackOp, text, key string) any {
	t.Helper()
	op, ok := findInsert(ops, text)
	if !ok {
		t.Fatalf("no operation inserts %q; ops: %+v", text, ops)
	}
	return op.Attributes[key]
}

func TestSlackInlineAttributes(t *testing.T) {
	ops := renderSlack(t, "plain **bold** *italic* ~~gone~~ `code` [label](https://example.com)")

	cases := []struct {
		text string
		key  string
		want any
	}{
		{"bold", "bold", true},
		{"italic", "italic", true},
		{"gone", "strike", true},
		{"code", "code", true},
		{"label", "link", "https://example.com"},
	}
	for _, tc := range cases {
		if got := attrOf(t, ops, tc.text, tc.key); got != tc.want {
			t.Errorf("%q attribute %s = %v, want %v", tc.text, tc.key, got, tc.want)
		}
	}

	// Plain text must not inherit formatting from its neighbours.
	if op, ok := findInsert(ops, "plain "); !ok || op.Attributes != nil {
		t.Errorf("leading plain text carried attributes: %+v", op)
	}
}

func TestSlackBlockAttributesRideOnNewline(t *testing.T) {
	// Quill marks a line by attributing the newline that ends it, so the text
	// itself must stay unattributed.
	ops := renderSlack(t, "> quoted line")

	if op, ok := findInsert(ops, "quoted line"); !ok || op.Attributes != nil {
		t.Errorf("quote text should be unattributed, got %+v", op)
	}
	var found bool
	for _, op := range ops {
		if op.Insert == "\n" && op.Attributes["blockquote"] == true {
			found = true
		}
	}
	if !found {
		t.Errorf("no newline carried blockquote attribute; ops: %+v", ops)
	}
}

func TestSlackHeadingUsesHeaderLevel(t *testing.T) {
	ops := renderSlack(t, "# One\n\n## Two")

	var levels []float64
	for _, op := range ops {
		if header, ok := op.Attributes["header"]; ok {
			levels = append(levels, header.(float64))
		}
	}
	if len(levels) != 2 || levels[0] != 1 || levels[1] != 2 {
		t.Errorf("header levels = %v, want [1 2]", levels)
	}
}

// Slack drops the header attribute, so heading text must also be bold or it
// pastes as ordinary body text with no emphasis at all.
func TestSlackHeadingTextIsBold(t *testing.T) {
	ops := renderSlack(t, "# One\n\n## Two")

	for _, text := range []string{"One", "Two"} {
		if got := attrOf(t, ops, text, "bold"); got != true {
			t.Errorf("heading %q bold = %v, want true", text, got)
		}
	}
}

func TestSlackNestedListIndent(t *testing.T) {
	ops := renderSlack(t, "- top\n  - nested\n")

	var indents []any
	for _, op := range ops {
		if op.Insert == "\n" && op.Attributes["list"] == "bullet" {
			indents = append(indents, op.Attributes["indent"])
		}
	}
	if len(indents) != 2 {
		t.Fatalf("got %d bullet lines, want 2; ops: %+v", len(indents), ops)
	}
	if indents[0] != nil {
		t.Errorf("top-level bullet has indent %v, want none", indents[0])
	}
	if indents[1] != float64(1) {
		t.Errorf("nested bullet indent = %v, want 1", indents[1])
	}
}

func TestSlackOrderedListAndCodeBlock(t *testing.T) {
	ops := renderSlack(t, "1. first\n2. second\n\n```go\nline one\nline two\n```")

	var ordered, codeLines int
	for _, op := range ops {
		if op.Attributes["list"] == "ordered" {
			ordered++
		}
		if op.Attributes["code-block"] == true {
			codeLines++
		}
	}
	if ordered != 2 {
		t.Errorf("ordered list lines = %d, want 2", ordered)
	}
	// Each code line is marked individually, which is how Quill models a block.
	if codeLines != 2 {
		t.Errorf("code-block lines = %d, want 2", codeLines)
	}
}

// The constructs below have no Slack equivalent. They must degrade to
// something readable rather than vanish.
func TestSlackFlattensUnsupportedConstructs(t *testing.T) {
	t.Run("table keeps every cell and marks the header in the delta", func(t *testing.T) {
		ops := renderSlack(t, "| a | b |\n|---|---|\n| 1 | 2 |")

		if got := attrOf(t, ops, "a", "bold"); got != true {
			t.Errorf("header cell not bold: %v", got)
		}
		var text strings.Builder
		for _, op := range ops {
			text.WriteString(op.Insert)
		}
		for _, cell := range []string{"a", "b", "1", "2"} {
			if !strings.Contains(text.String(), cell) {
				t.Errorf("table cell %q missing from %q", cell, text.String())
			}
		}
	})

	t.Run("image becomes a link to its source", func(t *testing.T) {
		ops := renderSlack(t, "![alt text](https://example.com/x.png)")
		if got := attrOf(t, ops, "alt text", "link"); got != "https://example.com/x.png" {
			t.Errorf("image link = %v", got)
		}
	})

	t.Run("horizontal rule becomes a divider", func(t *testing.T) {
		// Unattributed runs merge, so the divider arrives inside a combined
		// insert rather than as an operation of its own.
		ops := renderSlack(t, "above\n\n---\n\nbelow")
		var text strings.Builder
		for _, op := range ops {
			text.WriteString(op.Insert)
		}
		if !strings.Contains(text.String(), "────────") {
			t.Errorf("no divider line in %q", text.String())
		}
	})

	t.Run("task list keeps its checked state", func(t *testing.T) {
		ops := renderSlack(t, "- [x] done\n- [ ] todo")
		var text strings.Builder
		for _, op := range ops {
			text.WriteString(op.Insert)
		}
		if !strings.Contains(text.String(), "☑") || !strings.Contains(text.String(), "☐") {
			t.Errorf("task states missing from %q", text.String())
		}
	})
}

func TestSlackHardLineBreakStaysInBlock(t *testing.T) {
	// A break inside a quote must remain quoted.
	ops := renderSlack(t, "> first\n> second")

	var quotedNewlines int
	for _, op := range ops {
		if op.Insert == "\n" && op.Attributes["blockquote"] == true {
			quotedNewlines++
		}
	}
	if quotedNewlines != 2 {
		t.Errorf("quoted lines = %d, want 2; ops: %+v", quotedNewlines, ops)
	}
}

func TestSlackDocumentEndsWithoutTrailingBlankLines(t *testing.T) {
	message, err := MarkdownToSlack("one\n\ntwo\n")
	if err != nil {
		t.Fatalf("MarkdownToSlack() error = %v", err)
	}
	if strings.HasSuffix(message.Delta, `{"insert":"\n\n"}]}`) {
		t.Errorf("delta ends with blank lines: %s", message.Delta)
	}
	if message.PlainText == "" {
		t.Error("plain-text fallback is empty")
	}
}

func TestSlackEmptyInputProducesValidDocument(t *testing.T) {
	message, err := MarkdownToSlack("")
	if err != nil {
		t.Fatalf("MarkdownToSlack() error = %v", err)
	}
	ops := decodeOps(t, message.Delta)
	// Quill requires a document to end in a newline; an empty message is a
	// single empty line rather than an empty op list.
	if len(ops) != 1 || ops[0].Insert != "\n" {
		t.Errorf("empty document ops = %+v, want one newline", ops)
	}
}

func TestSlackFormattingDiagnostics(t *testing.T) {
	cases := []struct {
		name     string
		markdown string
		want     SlackFormatting
		warning  string
	}{
		{"plain fence", "Before\n\n```\na  b\nc  d\n```\n\nAfter", SlackFormatting{CodeBlocks: 1, CodeLines: 2}, ""},
		{"indented rows", "Before\n\n```\n  a  b\n  c  d\n```\n\nAfter", SlackFormatting{CodeBlocks: 1, CodeLines: 2}, ""},
		{"four-backtick fence with literal fences", "````md\n```\n| a | b |\n```\n````", SlackFormatting{CodeBlocks: 1, CodeLines: 3, CodeLanguages: 1}, ""},
		{"tilde fence", "~~~go\ncode\n~~~", SlackFormatting{CodeBlocks: 1, CodeLines: 1, CodeLanguages: 1}, ""},
		{"headings", "# One\n\ntext\n\n### Three", SlackFormatting{Headings: 2}, ""},
		{"dividers", "above\n\n---\n\nmiddle\n\n***\n\nbelow", SlackFormatting{Dividers: 2}, ""},
		{"indented code", "Before\n\n    code\n", SlackFormatting{CodeBlocks: 1, CodeLines: 1}, ""},
		{"blank code line", "```\nfirst\n\nlast\n```", SlackFormatting{CodeBlocks: 1, CodeLines: 3}, ""},
		{"separate blocks", "```\none\n```\n\n```\ntwo\n```", SlackFormatting{CodeBlocks: 2, CodeLines: 2}, ""},
		{"adjacent fences", "```\none\n```\n```\ntwo\n```", SlackFormatting{CodeBlocks: 2, CodeLines: 2}, ""},
		{"empty fence emits no code lines", "```\n```", SlackFormatting{}, ""},
		{"inline code", "Use `one` and ``a ` b``.", SlackFormatting{InlineCodeSpans: 2}, ""},
		{"two backticks across lines", "``\na  b\nc  d\n``", SlackFormatting{InlineCodeSpans: 1}, "multiline_inline_code"},
		{"fence inside paragraph", "Before ```a  b\nc  d``` after", SlackFormatting{InlineCodeSpans: 1}, "multiline_inline_code"},
		{"pipe table", "| label | value |\n|---|---|\n| long label | x |", SlackFormatting{Tables: 1, NativeTables: 1}, ""},
		{"table among text", "Intro\n\n| a | b |\n|---|---|\n| 1 | 2 |", SlackFormatting{Tables: 1, NativeTables: 1}, "table_needs_inline_support"},
		{"table in a list", "- item\n\n  | a | b |\n  |---|---|\n  | 1 | 2 |", SlackFormatting{Tables: 1}, "table_flattened"},
		{"prose pipes are not a table", "Use a | b.", SlackFormatting{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			message, err := MarkdownToSlack(tc.markdown)
			if err != nil {
				t.Fatal(err)
			}
			if message.Formatting != tc.want {
				t.Errorf("formatting = %+v, want %+v", message.Formatting, tc.want)
			}
			if tc.warning == "" {
				if len(message.Warnings) != 0 {
					t.Errorf("unexpected warnings: %+v", message.Warnings)
				}
			} else if len(message.Warnings) != 1 || message.Warnings[0].Code != tc.warning {
				t.Errorf("warnings = %+v, want %s", message.Warnings, tc.warning)
			}

			// Diagnostics must agree with the actual attributes sent to Slack.
			var codeLines, codeBlocks int
			var previousCodeLine bool
			for _, op := range decodeOps(t, message.Delta) {
				for range strings.Count(op.Insert, "\n") {
					isCode := op.Attributes["code-block"] == true
					if isCode {
						codeLines++
						if !previousCodeLine {
							codeBlocks++
						}
					}
					previousCodeLine = isCode
				}
			}
			if codeLines != message.Formatting.CodeLines || codeBlocks != message.Formatting.CodeBlocks {
				t.Errorf("delta has %d code blocks / %d lines, report claims %+v", codeBlocks, codeLines, message.Formatting)
			}
		})
	}
}

// Both variants used in the September 2-3 incident must preserve padding and
// format every table row. Neither requires changing the fence or copy tool.
func TestSlackFencedTablePreservesPadding(t *testing.T) {
	for _, indent := range []string{"", "  "} {
		rows := indent + "name   value\n" + indent + "alpha  10\n" + indent + "beta   20\n"
		message, err := MarkdownToSlack("Before\n\n```\n" + rows + "```\n\nAfter")
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for _, op := range decodeOps(t, message.Delta) {
			text.WriteString(op.Insert)
		}
		if !strings.Contains(text.String(), rows) {
			t.Errorf("padding lost for indent %q: %q", indent, text.String())
		}
		if message.Formatting.CodeBlocks != 1 || message.Formatting.CodeLines != 3 {
			t.Errorf("unexpected formatting: %+v", message.Formatting)
		}
		if strings.Contains(message.PlainText, "```") {
			t.Error("plain text unexpectedly contains fence markers")
		}
	}
}

func renderSlackBlocks(t *testing.T, markdown string) (*SlackMessage, []map[string]any) {
	t.Helper()
	message, err := MarkdownToSlack(markdown)
	if err != nil {
		t.Fatalf("MarkdownToSlack() error = %v", err)
	}
	if message.BlockKit == "" {
		return message, nil
	}
	var blocks []map[string]any
	if err := json.Unmarshal([]byte(message.BlockKit), &blocks); err != nil {
		t.Fatalf("block kit is not a JSON array: %v", err)
	}
	for _, block := range blocks {
		if id, _ := block["block_id"].(string); id == "" {
			t.Errorf("block without block_id: %+v", block)
		}
		delete(block, "block_id")
	}
	return message, blocks
}

func jsonOf(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestSlackTableBecomesTableBlock(t *testing.T) {
	message, blocks := renderSlackBlocks(t, "| Location | Signal |  |\n|---|---|---|\n| Ellie Lane, Poway | **3 bars** | `x` |\n| Westview Road | [map](https://example.com) |")

	want := `[{"rows":[` +
		`[{"elements":[{"elements":[{"style":{"bold":true},"text":"Location","type":"text"}],"type":"rich_text_section"}],"type":"rich_text"},` +
		`{"elements":[{"elements":[{"style":{"bold":true},"text":"Signal","type":"text"}],"type":"rich_text_section"}],"type":"rich_text"},null],` +
		`[{"text":"Ellie Lane, Poway","type":"raw_text"},` +
		`{"elements":[{"elements":[{"style":{"bold":true},"text":"3 bars","type":"text"}],"type":"rich_text_section"}],"type":"rich_text"},` +
		`{"elements":[{"elements":[{"style":{"code":true},"text":"x","type":"text"}],"type":"rich_text_section"}],"type":"rich_text"}],` +
		`[{"text":"Westview Road","type":"raw_text"},` +
		`{"elements":[{"elements":[{"text":"map","type":"link","url":"https://example.com"}],"type":"rich_text_section"}],"type":"rich_text"},null]` +
		`],"type":"table"}]`
	if got := jsonOf(t, blocks); got != want {
		t.Errorf("blocks =\n%s\nwant\n%s", got, want)
	}

	if len(message.Warnings) != 0 {
		t.Errorf("a table on its own pastes natively everywhere; warnings: %+v", message.Warnings)
	}
	var text strings.Builder
	for _, op := range decodeOps(t, message.Delta) {
		text.WriteString(op.Insert)
	}
	if !strings.Contains(text.String(), "Ellie Lane, Poway  |  3 bars") {
		t.Errorf("delta lost the text-row fallback: %q", text.String())
	}
}

func TestSlackBlocksSurroundTableWithRichText(t *testing.T) {
	markdown := "Readings from **Poway**:\n\n" +
		"| a | b |\n|---|---|\n| 1 | 2 |\n\n" +
		"Next:\n\n" +
		"1. first\n   - nested [link](https://example.com)\n2. second\n\n" +
		"> quoted\n> lines\n\n" +
		"```\ncode  one\ncode  two\n```\n\n" +
		"Done ~~not~~."
	_, blocks := renderSlackBlocks(t, markdown)
	if len(blocks) != 3 || blocks[0]["type"] != "rich_text" || blocks[1]["type"] != "table" || blocks[2]["type"] != "rich_text" {
		t.Fatalf("blocks = %s", jsonOf(t, blocks))
	}

	before := `[{"elements":[{"text":"Readings from ","type":"text"},{"style":{"bold":true},"text":"Poway","type":"text"},{"text":":\n","type":"text"}],"type":"rich_text_section"}]`
	if got := jsonOf(t, blocks[0]["elements"]); got != before {
		t.Errorf("text before table =\n%s\nwant\n%s", got, before)
	}

	after := `[` +
		`{"elements":[{"text":"Next:\n\n","type":"text"}],"type":"rich_text_section"},` +
		`{"elements":[{"elements":[{"text":"first","type":"text"}],"type":"rich_text_section"}],"indent":0,"style":"ordered","type":"rich_text_list"},` +
		`{"elements":[{"elements":[{"text":"nested ","type":"text"},{"text":"link","type":"link","url":"https://example.com"}],"type":"rich_text_section"}],"indent":1,"style":"bullet","type":"rich_text_list"},` +
		`{"elements":[{"elements":[{"text":"second","type":"text"}],"type":"rich_text_section"}],"indent":0,"offset":1,"style":"ordered","type":"rich_text_list"},` +
		`{"elements":[{"text":"\n","type":"text"}],"type":"rich_text_section"},` +
		`{"elements":[{"text":"quoted\nlines","type":"text"}],"type":"rich_text_quote"},` +
		`{"elements":[{"text":"\n","type":"text"}],"type":"rich_text_section"},` +
		`{"elements":[{"text":"code  one\ncode  two","type":"text"}],"type":"rich_text_preformatted"},` +
		`{"elements":[{"text":"\nDone ","type":"text"},{"style":{"strike":true},"text":"not","type":"text"},{"text":".\n","type":"text"}],"type":"rich_text_section"}` +
		`]`
	if got := jsonOf(t, blocks[2]["elements"]); got != after {
		t.Errorf("text after table =\n%s\nwant\n%s", got, after)
	}
}

func TestSlackQuotedListAndCodeCarryBorder(t *testing.T) {
	_, blocks := renderSlackBlocks(t, "| a | b |\n|---|---|\n| 1 | 2 |\n\n> - item\n>\n> ```\n> code\n> ```")
	if len(blocks) != 2 {
		t.Fatalf("blocks = %s", jsonOf(t, blocks))
	}
	want := `[` +
		`{"border":1,"elements":[{"elements":[{"text":"item","type":"text"}],"type":"rich_text_section"}],"indent":0,"style":"bullet","type":"rich_text_list"},` +
		`{"border":1,"elements":[{"text":"code","type":"text"}],"type":"rich_text_preformatted"}` +
		`]`
	if got := jsonOf(t, blocks[1]["elements"]); got != want {
		t.Errorf("quoted content =\n%s\nwant\n%s", got, want)
	}
}

// Slack's composer pastes and sends several tables in one message: checked by
// pasting two table blocks, alone and between text, into the channel and
// thread composers.
func TestSlackEveryTopLevelTableIsNative(t *testing.T) {
	t.Run("two tables", func(t *testing.T) {
		message, blocks := renderSlackBlocks(t, "| a | b |\n|---|---|\n| 1 | 2 |\n\n| c | d |\n|---|---|\n| 3 | 4 |")
		if message.Formatting.Tables != 2 || message.Formatting.NativeTables != 2 {
			t.Errorf("formatting = %+v", message.Formatting)
		}
		if len(blocks) != 2 || blocks[0]["type"] != "table" || blocks[1]["type"] != "table" {
			t.Fatalf("blocks = %s", jsonOf(t, blocks))
		}
		if got := jsonOf(t, blocks[1]["rows"]); !strings.Contains(got, `"text":"c"`) || !strings.Contains(got, `"text":"4","type":"raw_text"`) {
			t.Errorf("second table block = %s", got)
		}
		want := []SlackWarning{{Code: "table_needs_inline_support", Message: "Tables 1 and 2 paste as native tables in Slack composers that place tables among other content. Older Slack composers attach a pasted table only when it is the whole message, and paste these as text rows. If they arrive as text rows, copy each table as a separate message."}}
		if got := jsonOf(t, message.Warnings); got != jsonOf(t, want) {
			t.Errorf("warnings = %s", got)
		}
	})

	t.Run("tables between text", func(t *testing.T) {
		message, blocks := renderSlackBlocks(t, "First:\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nSecond:\n\n| c | d |\n|---|---|\n| 3 | 4 |\n\nEnd.")
		var types []any
		for _, block := range blocks {
			types = append(types, block["type"])
		}
		if got := jsonOf(t, types); got != `["rich_text","table","rich_text","table","rich_text"]` {
			t.Fatalf("block types = %s", got)
		}
		if got := jsonOf(t, blocks[2]["elements"]); got != `[{"elements":[{"text":"Second:\n","type":"text"}],"type":"rich_text_section"}]` {
			t.Errorf("text between tables = %s", got)
		}
		if message.Formatting.NativeTables != 2 || len(message.Warnings) != 1 || message.Warnings[0].Code != "table_needs_inline_support" {
			t.Errorf("formatting = %+v, warnings = %+v", message.Formatting, message.Warnings)
		}
	})
}

func TestSlackTableFlattenedWarnings(t *testing.T) {
	table := "| a | b |\n|---|---|\n| 1 | 2 |"
	wide := "|" + strings.Repeat(" h |", slackTableMaxColumns+1) + "\n|" + strings.Repeat("---|", slackTableMaxColumns+1)
	long := "| a | b |\n|---|---|\n" + strings.Repeat("| 1 | 2 |\n", slackTableMaxRows)
	dense := "| a |\n|---|\n| " + strings.Repeat("x", slackTableMaxCharacters) + " |"
	half := "| a |\n|---|\n| " + strings.Repeat("x", slackTableMaxCharacters/2) + " |"
	cases := []struct {
		name    string
		input   string
		native  int
		warning SlackWarning
	}{
		{"inside a list", "- item\n\n  " + strings.ReplaceAll(table, "\n", "\n  "), 0, SlackWarning{
			Code: "table_flattened", Table: 1, Reason: "in_list",
			Message: "The table became text rows separated by pipes: it is inside a list, and Slack places tables only outside lists and quotes. To make it a native table, move it out of the list.",
		}},
		{"inside a quote", "> " + strings.ReplaceAll(table, "\n", "\n> "), 0, SlackWarning{
			Code: "table_flattened", Table: 1, Reason: "in_quote",
			Message: "The table became text rows separated by pipes: it is inside a quote, and Slack places tables only outside lists and quotes. To make it a native table, move it out of the quote.",
		}},
		{"too many rows", long, 0, SlackWarning{
			Code: "table_flattened", Table: 1, Reason: "over_limit",
			Message: "The table became text rows separated by pipes: it has 101 rows, and a Slack table holds at most 100. To make it a native table, split it into tables of at most 100 rows.",
		}},
		{"too many columns", wide, 0, SlackWarning{
			Code: "table_flattened", Table: 1, Reason: "over_limit",
			Message: "The table became text rows separated by pipes: it has 21 columns, and a Slack table holds at most 20. To make it a native table, cut it to at most 20 columns.",
		}},
		{"too much text in one table", dense, 0, SlackWarning{
			Code: "table_flattened", Table: 1, Reason: "over_limit",
			Message: "The table became text rows separated by pipes: its cells hold 10001 characters of text, and Slack allows 10000 across all tables in a message. To make it a native table, split it across messages or shorten its cells.",
		}},
		{"too much text across tables", half + "\n\n" + half + "\n\n" + table, 2, SlackWarning{
			Code: "table_flattened", Table: 2, Reason: "over_limit",
			Message: "Table 2 of 3 became text rows separated by pipes: its 5001 characters of cell text would bring this message's native tables to 10002, and Slack allows 10000 across all tables in a message. To make it a native table, copy it as a separate message, or move some of its contents into prose.",
		}},
		{"over a limit and inside a list", "- item\n\n  " + strings.ReplaceAll(wide, "\n", "\n  ") + "\n\n" + table, 1, SlackWarning{
			Code: "table_flattened", Table: 1, Reason: "over_limit",
			Message: "Table 1 of 2 became text rows separated by pipes: it has 21 columns, and a Slack table holds at most 20; it is inside a list, and Slack places tables only outside lists and quotes. To make it a native table, cut it to at most 20 columns and move it out of the list.",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			message, blocks := renderSlackBlocks(t, tc.input)
			if message.Formatting.NativeTables != tc.native {
				t.Errorf("native tables = %d, want %d", message.Formatting.NativeTables, tc.native)
			}
			var tableBlocks int
			for _, block := range blocks {
				if block["type"] == "table" {
					tableBlocks++
				}
			}
			if tableBlocks != tc.native {
				t.Errorf("table blocks = %d, want %d", tableBlocks, tc.native)
			}
			var flattened []SlackWarning
			for _, warning := range message.Warnings {
				if warning.Code == "table_flattened" {
					flattened = append(flattened, warning)
				}
			}
			if len(flattened) != 1 || flattened[0] != tc.warning {
				t.Errorf("table_flattened warnings = %s\nwant %s", jsonOf(t, flattened), jsonOf(t, tc.warning))
			}
		})
	}
}

func TestSlackInlineSupportWarningNamesTheTable(t *testing.T) {
	message, _ := renderSlackBlocks(t, "- item\n\n  | a |\n  |---|\n  | 1 |\n\n| b |\n|---|\n| 2 |")
	want := SlackWarning{
		Code: "table_needs_inline_support", Table: 2,
		Message: "Table 2 of 2 pastes as a native table in Slack composers that place tables among other content. Older Slack composers attach a pasted table only when it is the whole message, and paste this one as text rows. If it arrives as text rows, copy the table as a separate message.",
	}
	if len(message.Warnings) != 2 || message.Warnings[1] != want {
		t.Errorf("warnings = %s", jsonOf(t, message.Warnings))
	}
}

func TestSlackWithoutTableHasNoBlockKit(t *testing.T) {
	message, _ := renderSlackBlocks(t, "**bold**\n\n- item\n\n```\ncode\n```")
	if message.BlockKit != "" {
		t.Errorf("block kit = %s", message.BlockKit)
	}
}

func TestSlackHeadingsDividersAndCodeLanguagesBecomeBlocks(t *testing.T) {
	message, blocks := renderSlackBlocks(t, "# Title with `code`\n\nIntro **bold**.\n\n---\n\n#### Deep\n\n```go\nfmt.Println(1)\n```\n\n```\nplain\n```")
	if len(message.Warnings) != 0 {
		t.Errorf("warnings = %s", jsonOf(t, message.Warnings))
	}
	if len(blocks) != 1 || blocks[0]["type"] != "rich_text" {
		t.Fatalf("blocks = %s", jsonOf(t, blocks))
	}
	want := `[` +
		`{"elements":[{"text":"Title with ","type":"text"},{"style":{"code":true},"text":"code","type":"text"}],"level":1,"type":"rich_text_header"},` +
		`{"elements":[{"text":"Intro ","type":"text"},{"style":{"bold":true},"text":"bold","type":"text"},{"text":".\n","type":"text"}],"type":"rich_text_section"},` +
		`{"type":"rich_text_divider"},` +
		`{"elements":[{"text":"Deep","type":"text"}],"level":3,"type":"rich_text_header"},` +
		`{"elements":[{"text":"fmt.Println(1)","type":"text"}],"language":"go","type":"rich_text_preformatted"},` +
		`{"elements":[{"text":"\n","type":"text"}],"type":"rich_text_section"},` +
		`{"elements":[{"text":"plain","type":"text"}],"type":"rich_text_preformatted"}` +
		`]`
	if got := jsonOf(t, blocks[0]["elements"]); got != want {
		t.Errorf("elements =\n%s\nwant\n%s", got, want)
	}
}

func TestSlackDeltaKeepsFallbacksWithoutInternalAttributes(t *testing.T) {
	message, err := MarkdownToSlack("## Title\n\n---\n\n```go\nx\n```")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(message.Delta, "clippy-") {
		t.Errorf("delta carries internal attributes: %s", message.Delta)
	}
	ops := decodeOps(t, message.Delta)
	if got := attrOf(t, ops, "Title", "bold"); got != true {
		t.Errorf("heading not bold in delta: %v", got)
	}
	var text strings.Builder
	for _, op := range ops {
		text.WriteString(op.Insert)
	}
	if !strings.Contains(text.String(), "────────") {
		t.Errorf("no divider line in %q", text.String())
	}
	if got := attrOf(t, ops, "\n", "code-block"); got != nil && got != true {
		t.Errorf("code-block attribute = %v", got)
	}
}

func TestSlackHeadingInListOrQuoteStaysInIt(t *testing.T) {
	_, blocks := renderSlackBlocks(t, "- # in list\n\n> # in quote\n\n# top")
	want := `[` +
		`{"elements":[{"elements":[{"style":{"bold":true},"text":"in list","type":"text"}],"type":"rich_text_section"}],"indent":0,"style":"bullet","type":"rich_text_list"},` +
		`{"elements":[{"text":"\n","type":"text"}],"type":"rich_text_section"},` +
		`{"elements":[{"style":{"bold":true},"text":"in quote","type":"text"}],"type":"rich_text_quote"},` +
		`{"elements":[{"text":"top","type":"text"}],"level":1,"type":"rich_text_header"}` +
		`]`
	if len(blocks) != 1 {
		t.Fatalf("blocks = %s", jsonOf(t, blocks))
	}
	if got := jsonOf(t, blocks[0]["elements"]); got != want {
		t.Errorf("elements =\n%s\nwant\n%s", got, want)
	}
}

func TestSlackHeadingBesideTable(t *testing.T) {
	message, blocks := renderSlackBlocks(t, "## Readings\n\n| a | b |\n|---|---|\n| 1 | 2 |")
	if len(blocks) != 2 || blocks[1]["type"] != "table" {
		t.Fatalf("blocks = %s", jsonOf(t, blocks))
	}
	if got := jsonOf(t, blocks[0]["elements"]); got != `[{"elements":[{"text":"Readings","type":"text"}],"level":2,"type":"rich_text_header"}]` {
		t.Errorf("heading = %s", got)
	}
	if message.Formatting.Headings != 1 || message.Formatting.NativeTables != 1 {
		t.Errorf("formatting = %+v", message.Formatting)
	}
}
